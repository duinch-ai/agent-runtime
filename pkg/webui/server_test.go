package webui

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/service"
	"github.com/duinch-ai/agent-runtime/pkg/types"
)

func TestAuthLoginLogoutFlow(t *testing.T) {
	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         "test-app",
		DataDirectory: t.TempDir(),
	}, nil)
	srv := NewServer(svc, Options{AuthToken: "secret-token-123"})
	handler := srv.Handler()

	// 1. Unauthenticated /api/auth/status is accessible and reports authRequired=true, authenticated=false.
	req := httptest.NewRequest(http.MethodGet, "/api/auth/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status endpoint code = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"authenticated":false`) {
		t.Fatalf("unexpected status body: %s", rec.Body.String())
	}

	// 2. Protected /api/* route rejects unauthenticated request.
	req = httptest.NewRequest(http.MethodGet, "/api/selection", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("protected route without token code = %d, want 401", rec.Code)
	}

	// 3. Login with wrong token fails with 401.
	req = httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"token":"wrong"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login with wrong token code = %d, want 401", rec.Code)
	}

	// 4. Login with valid token sets HttpOnly cookie and unlocks protected endpoints.
	req = httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"token":"secret-token-123"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Proto", "https")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login with valid token code = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	var authCookie *http.Cookie
	for _, c := range cookies {
		if c.Name == authCookieName {
			authCookie = c
			break
		}
	}
	if authCookie == nil || !authCookie.HttpOnly || !authCookie.Secure || authCookie.Value != "secret-token-123" {
		t.Fatalf("unexpected auth cookie: %+v", authCookie)
	}

	// 5. Cookie authenticates /api/selection and /api/auth/status.
	req = httptest.NewRequest(http.MethodGet, "/api/selection", nil)
	req.AddCookie(authCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("protected route with cookie code = %d, want 200", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/auth/status", nil)
	req.AddCookie(authCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"authenticated":true`) {
		t.Fatalf("expected authenticated=true with cookie, got: %s", rec.Body.String())
	}

	// 6. Logout clears the cookie.
	req = httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	req.AddCookie(authCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout code = %d, want 200", rec.Code)
	}
	var cleared *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == authCookieName {
			cleared = c
			break
		}
	}
	if cleared == nil || cleared.MaxAge >= 0 {
		t.Fatalf("expected cleared cookie with MaxAge < 0, got: %+v", cleared)
	}

	// 7. Local direct request (loopback, localhost/127.0.0.1, no proxy headers) does not require auth.
	localReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4317/api/selection", nil)
	localReq.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, localReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("local direct request code = %d, want 200", rec.Code)
	}

	localStatus := httptest.NewRequest(http.MethodGet, "http://localhost:4317/api/auth/status", nil)
	localStatus.RemoteAddr = "[::1]:54321"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, localStatus)
	if !strings.Contains(rec.Body.String(), `"authRequired":false`) {
		t.Fatalf("expected authRequired=false for local direct request, got: %s", rec.Body.String())
	}

	// 8. Proxied/tunnel request from loopback TCP peer still requires auth when forwarding headers are set.
	tunnelReq := httptest.NewRequest(http.MethodGet, "https://agent-runtime.duinch.app/api/selection", nil)
	tunnelReq.RemoteAddr = "127.0.0.1:54321"
	tunnelReq.Header.Set("Cf-Connecting-Ip", "203.0.113.10")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, tunnelReq)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("tunnel request without token code = %d, want 401", rec.Code)
	}
}

func TestCloudflareAccessJWTAuth(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(cfJWKSResponse{
			Keys: []cfJWK{{
				Kid: "test-kid",
				Kty: "RSA",
				Alg: "RS256",
				N:   base64.RawURLEncoding.EncodeToString(priv.N.Bytes()),
				E:   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(priv.E)).Bytes()),
			}},
		})
	}))
	defer jwksSrv.Close()

	signJWT := func(payload cfJWTPayload) string {
		hdrJSON, _ := json.Marshal(cfJWTHeader{Alg: "RS256", Kid: "test-kid"})
		payJSON, _ := json.Marshal(payload)
		unsigned := base64.RawURLEncoding.EncodeToString(hdrJSON) + "." + base64.RawURLEncoding.EncodeToString(payJSON)
		sum := sha256.Sum256([]byte(unsigned))
		sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
		if err != nil {
			t.Fatalf("sign jwt: %v", err)
		}
		return unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)
	}

	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         "test-app",
		DataDirectory: t.TempDir(),
	}, nil)
	srv := NewServer(svc, Options{AuthToken: "secret-token-123"})
	srv.cfAccess.certsURLOverride = jwksSrv.URL
	handler := srv.Handler()

	validJWT := signJWT(cfJWTPayload{
		Iss:   "https://duinch.cloudflareaccess.com",
		Email: "user@duinch.app",
		Exp:   time.Now().Add(10 * time.Minute).Unix(),
		Nbf:   time.Now().Add(-1 * time.Minute).Unix(),
	})

	// 1. Valid Cloudflare Access JWT from loopback peer (cloudflared) succeeds without token.
	req := httptest.NewRequest(http.MethodGet, "https://agent-runtime.duinch.app/api/selection", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Cf-Access-Jwt-Assertion", validJWT)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid cf access jwt code = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}

	// 1b. Valid Cloudflare Access JWT via CF_Authorization cookie (e.g. when /api/* bypasses Access header injection) succeeds.
	req = httptest.NewRequest(http.MethodGet, "https://agent-runtime.duinch.app/api/selection", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.AddCookie(&http.Cookie{Name: "CF_Authorization", Value: validJWT})
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid CF_Authorization cookie code = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}

	// 2. Same JWT from non-loopback peer is rejected.
	req = httptest.NewRequest(http.MethodGet, "https://agent-runtime.duinch.app/api/selection", nil)
	req.RemoteAddr = "192.168.1.50:54321"
	req.Header.Set("Cf-Access-Jwt-Assertion", validJWT)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("non-loopback cf access jwt code = %d, want 401", rec.Code)
	}

	// 3. Expired JWT is rejected.
	expiredJWT := signJWT(cfJWTPayload{
		Iss:   "https://duinch.cloudflareaccess.com",
		Email: "user@duinch.app",
		Exp:   time.Now().Add(-5 * time.Minute).Unix(),
	})
	req = httptest.NewRequest(http.MethodGet, "https://agent-runtime.duinch.app/api/selection", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Cf-Access-Jwt-Assertion", expiredJWT)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired cf access jwt code = %d, want 401", rec.Code)
	}
}

func TestRemotePasswordAndTOTPAuth(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(cfJWKSResponse{
			Keys: []cfJWK{{
				Kid: "test-kid",
				Kty: "RSA",
				Alg: "RS256",
				N:   base64.RawURLEncoding.EncodeToString(priv.N.Bytes()),
				E:   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(priv.E)).Bytes()),
			}},
		})
	}))
	defer jwksSrv.Close()

	hdrJSON, _ := json.Marshal(cfJWTHeader{Alg: "RS256", Kid: "test-kid"})
	payJSON, _ := json.Marshal(cfJWTPayload{
		Iss:   "https://duinch.cloudflareaccess.com",
		Email: "user@duinch.app",
		Exp:   time.Now().Add(10 * time.Minute).Unix(),
	})
	unsigned := base64.RawURLEncoding.EncodeToString(hdrJSON) + "." + base64.RawURLEncoding.EncodeToString(payJSON)
	sum := sha256.Sum256([]byte(unsigned))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
	cfJWT := unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)

	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         "test-app",
		DataDirectory: t.TempDir(),
	}, nil)
	srv := NewServer(svc, Options{AuthToken: "secret-token-123"})
	srv.cfAccess.certsURLOverride = jwksSrv.URL
	handler := srv.Handler()

	// 1. Enable remote password from local direct request.
	req := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:4317/api/auth/settings", strings.NewReader(`{"password":"my-pass-99"}`))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"passwordEnabled":true`) {
		t.Fatalf("enable password failed: %d %s", rec.Code, rec.Body.String())
	}

	// 2. When custom remote auth is enabled, Cloudflare Access JWT alone is NOT enough.
	req = httptest.NewRequest(http.MethodGet, "https://agent-runtime.duinch.app/api/selection", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.AddCookie(&http.Cookie{Name: "CF_Authorization", Value: cfJWT})
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when password is enabled even with CF_Authorization, got %d", rec.Code)
	}

	// 3. Setup TOTP and verify bad code is rejected, valid code enables TOTP.
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4317/api/auth/totp/setup", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("totp setup failed: %d", rec.Code)
	}
	var setupResp struct {
		Secret    string `json:"secret"`
		QRDataURL string `json:"qrDataUrl"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &setupResp)
	if !strings.HasPrefix(setupResp.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("expected qrDataUrl PNG data URL, got %q", setupResp.QRDataURL)
	}
	code, ok := generateTOTPCodeAt(setupResp.Secret, time.Now())
	if !ok || len(code) != 6 {
		t.Fatalf("failed to generate totp code")
	}

	req = httptest.NewRequest(http.MethodPut, "http://127.0.0.1:4317/api/auth/settings", strings.NewReader(`{"totpSecret":"`+setupResp.Secret+`","totpCode":"000000"}`))
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for wrong totp verification code, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPut, "http://127.0.0.1:4317/api/auth/settings", strings.NewReader(`{"totpSecret":"`+setupResp.Secret+`","totpCode":"`+code+`"}`))
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"totpEnabled":true`) {
		t.Fatalf("enable totp failed: %d %s", rec.Code, rec.Body.String())
	}

	// 4. Remote login requires BOTH password and passcode when both are enabled.
	req = httptest.NewRequest(http.MethodPost, "https://agent-runtime.duinch.app/api/auth/login", strings.NewReader(`{"password":"my-pass-99","passcode":"000000"}`))
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong passcode, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "https://agent-runtime.duinch.app/api/auth/login", strings.NewReader(`{"password":"my-pass-99","passcode":"`+code+`"}`))
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid password + passcode, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 5. Disable both -> Cloudflare Access JWT works again.
	req = httptest.NewRequest(http.MethodPut, "http://127.0.0.1:4317/api/auth/settings", strings.NewReader(`{"clearPassword":true,"clearTotp":true}`))
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear settings failed: %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "https://agent-runtime.duinch.app/api/selection", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.AddCookie(&http.Cookie{Name: "CF_Authorization", Value: cfJWT})
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with CF_Authorization after clearing custom auth, got %d", rec.Code)
	}
}

func TestGetSingleRuntimeAndStaticCache(t *testing.T) {
	svc := service.NewAgentRuntimeService(types.AgentHostConfig{
		AppID:         "test-app",
		DataDirectory: t.TempDir(),
	}, nil)
	srv := NewServer(svc)
	handler := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/api/runtimes/antigravity-cli", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/runtimes/antigravity-cli = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var view RuntimeView
	if err := json.NewDecoder(rec.Body).Decode(&view); err != nil {
		t.Fatalf("decode runtime view: %v", err)
	}
	if view.ID != types.RuntimeAntigravity {
		t.Fatalf("view.ID = %q, want %q", view.ID, types.RuntimeAntigravity)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/runtimes/not-a-valid-runtime", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid runtime id = %d, want 400", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/app.js?v=20261230-perf1", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /app.js?v=... = %d, want 200", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "max-age=3600") {
		t.Fatalf("versioned static asset Cache-Control = %q, want max-age=3600", cc)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("index Cache-Control = %q, want no-store", cc)
	}
	if body := rec.Body.String(); !strings.Contains(body, `favicon.svg?v=`) || !strings.Contains(body, `favicon.ico?v=`) || !strings.Contains(body, `apple-touch-icon.png?v=`) {
		t.Fatalf("index.html missing versioned favicon links")
	}

	for _, tc := range []struct {
		path     string
		wantType string
	}{
		{"/favicon.svg?v=1", "image/svg+xml"},
		{"/favicon.ico?v=1", "icon"},
		{"/apple-touch-icon.png?v=1", "image/png"},
	} {
		req = httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("GET %s = %d (%d bytes), want 200 non-empty", tc.path, rec.Code, rec.Body.Len())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, tc.wantType) {
			t.Fatalf("GET %s Content-Type = %q, want containing %q", tc.path, ct, tc.wantType)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "max-age=3600") {
			t.Fatalf("GET %s Cache-Control = %q, want max-age=3600", tc.path, cc)
		}
	}
}

func TestIsLocalCallbackURL(t *testing.T) {
	valid := []string{
		"http://localhost:54321/callback?code=abc&state=xyz",
		"http://127.0.0.1:8080/oauth2callback?code=123",
	}
	for _, u := range valid {
		if _, ok := isLocalCallbackURL(u); !ok {
			t.Fatalf("expected valid loopback callback URL: %q", u)
		}
	}
	invalid := []string{
		"https://example.com/callback?code=abc",
		"http://169.254.169.254:80/latest/meta-data",
		"http://localhost/no-port",
		"just-a-plain-auth-code",
	}
	for _, u := range invalid {
		if _, ok := isLocalCallbackURL(u); ok {
			t.Fatalf("expected rejected non-loopback/invalid URL: %q", u)
		}
	}
}
