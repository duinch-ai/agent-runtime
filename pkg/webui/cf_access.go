package webui

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

var validCFAccessIssuerRe = regexp.MustCompile(`^https://[a-z0-9-]+\.cloudflareaccess\.com$`)

type cfJWK struct {
	Kid string `json:"kid"`
	Kty string `json:"kty"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type cfJWKSResponse struct {
	Keys []cfJWK `json:"keys"`
}

type cfJWTHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

type cfJWTPayload struct {
	Iss   string `json:"iss"`
	Email string `json:"email"`
	Exp   int64  `json:"exp"`
	Nbf   int64  `json:"nbf"`
}

type cfCertCacheEntry struct {
	keys      map[string]*rsa.PublicKey
	fetchedAt time.Time
}

type cfAccessVerifier struct {
	mu               sync.Mutex
	cache            map[string]cfCertCacheEntry
	httpClient       *http.Client
	certsURLOverride string
}

func newCFAccessVerifier() *cfAccessVerifier {
	return &cfAccessVerifier{
		cache:      make(map[string]cfCertCacheEntry),
		httpClient: &http.Client{Timeout: 5 * time.Second},
	}
}

func isLoopbackPeer(remoteAddr string) bool {
	ipStr := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		ipStr = h
	}
	ip := net.ParseIP(strings.Trim(ipStr, "[]"))
	return ip != nil && ip.IsLoopback()
}

func (v *cfAccessVerifier) verifyRequest(r *http.Request, allowedTeam string, allowedEmails []string) (string, bool) {
	if v == nil {
		return "", false
	}
	token := strings.TrimSpace(r.Header.Get("Cf-Access-Jwt-Assertion"))
	if token == "" {
		if c, err := r.Cookie("CF_Authorization"); err == nil {
			token = strings.TrimSpace(c.Value)
		}
	}
	if token == "" {
		return "", false
	}
	if !isLoopbackPeer(r.RemoteAddr) {
		return "", false
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", false
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	var hdr cfJWTHeader
	if json.Unmarshal(hdrBytes, &hdr) != nil || hdr.Alg != "RS256" || hdr.Kid == "" {
		return "", false
	}

	payBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", false
	}
	var pay cfJWTPayload
	if json.Unmarshal(payBytes, &pay) != nil {
		return "", false
	}

	now := time.Now().Unix()
	if pay.Exp <= now || (pay.Nbf > 0 && pay.Nbf > now+60) {
		return "", false
	}
	if !validCFAccessIssuerRe.MatchString(pay.Iss) {
		return "", false
	}
	if allowedTeam != "" && !strings.EqualFold(pay.Iss, "https://"+strings.TrimSpace(allowedTeam)+".cloudflareaccess.com") {
		return "", false
	}
	if len(allowedEmails) > 0 {
		matched := false
		for _, allowed := range allowedEmails {
			if strings.EqualFold(strings.TrimSpace(allowed), strings.TrimSpace(pay.Email)) && pay.Email != "" {
				matched = true
				break
			}
		}
		if !matched {
			return "", false
		}
	}

	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", false
	}

	pubKey := v.getPublicKey(pay.Iss, hdr.Kid)
	if pubKey == nil {
		return "", false
	}

	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(pubKey, crypto.SHA256, digest[:], sigBytes) != nil {
		return "", false
	}
	return pay.Email, true
}

func (v *cfAccessVerifier) getPublicKey(issuer, kid string) *rsa.PublicKey {
	v.mu.Lock()
	entry, ok := v.cache[issuer]
	if ok && time.Since(entry.fetchedAt) < time.Hour {
		if k := entry.keys[kid]; k != nil {
			v.mu.Unlock()
			return k
		}
	}
	v.mu.Unlock()

	certsURL := issuer + "/cdn-cgi/access/certs"
	if v.certsURLOverride != "" {
		certsURL = v.certsURLOverride
	}
	resp, err := v.httpClient.Get(certsURL)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}

	var jwks cfJWKSResponse
	if json.NewDecoder(resp.Body).Decode(&jwks) != nil {
		return nil
	}

	keys := make(map[string]*rsa.PublicKey, len(jwks.Keys))
	for _, k := range jwks.Keys {
		if k.Kty != "RSA" || k.Kid == "" || k.N == "" || k.E == "" {
			continue
		}
		nBytes, err1 := base64.RawURLEncoding.DecodeString(k.N)
		eBytes, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(nBytes) == 0 || len(eBytes) == 0 {
			continue
		}
		var eInt int
		for _, b := range eBytes {
			eInt = (eInt << 8) | int(b)
		}
		if eInt <= 0 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{
			N: new(big.Int).SetBytes(nBytes),
			E: eInt,
		}
	}

	v.mu.Lock()
	v.cache[issuer] = cfCertCacheEntry{keys: keys, fetchedAt: time.Now()}
	v.mu.Unlock()
	return keys[kid]
}
