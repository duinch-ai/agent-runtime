package discovery

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/duinch-ai/agent-runtime/pkg/types"
)

const (
	claudeKeychainService     = "Claude Code-credentials"
	agyKeychainService        = "gemini"
	agyKeychainUnifiedAccount = "antigravity-unified"
	agyKeychainAccount        = "antigravity"
	agyKeychainAcpAccount     = "antigravity-acp"
	agyUnifiedVaultFile       = "keychain-antigravity-unified.dat"
	agyUnifiedSessionMarker   = "antigravity-unified-session"
)

var (
	errKeychainItemNotFound      = errors.New("keychain item not found")
	darwinKeychainReadAccount    = readDarwinKeychainAccount
	darwinKeychainReadAccountErr = readDarwinKeychainAccountErr
	darwinKeychainWriteAccount   = writeDarwinKeychainAccount
	darwinKeychainDeleteAccount  = deleteDarwinKeychainAccount
)

// VaultCaptureResult describes metadata extracted when snapshotting host credentials.
type VaultCaptureResult struct {
	Captured    bool
	ReadError   bool
	Account     string
	Billing     types.AgentRuntimeBilling
	Fingerprint string
}

// SupportsHostVault reports whether rt has built-in host credential vault/symlink support.
func SupportsHostVault(rt types.AgentRuntimeID) bool {
	switch rt {
	case types.RuntimeClaudeCode, types.RuntimeCodex, types.RuntimeOpenCode, types.RuntimeAntigravity:
		return true
	default:
		return false
	}
}

func resolveHome(home string) (string, error) {
	if home != "" {
		return home, nil
	}
	return os.UserHomeDir()
}

// HostAuthFilePath returns the native host credential file path for rt.
func HostAuthFilePath(rt types.AgentRuntimeID, homeDir string) (string, error) {
	home, err := resolveHome(homeDir)
	if err != nil {
		return "", err
	}
	switch rt {
	case types.RuntimeCodex:
		return filepath.Join(home, ".codex", "auth.json"), nil
	case types.RuntimeClaudeCode:
		return filepath.Join(home, ".claude", ".credentials.json"), nil
	case types.RuntimeOpenCode:
		return openCodeHostAuthPath(home), nil
	case types.RuntimeAntigravity:
		return filepath.Join(home, ".gemini", "antigravity-cli", ".keychain-antigravity.dat"), nil
	default:
		return "", fmt.Errorf("no host auth file for %s", rt)
	}
}

// ProfileAuthFilePath returns the credential file path inside a profile's vault directory.
func ProfileAuthFilePath(rt types.AgentRuntimeID, vaultDir string) string {
	switch rt {
	case types.RuntimeClaudeCode:
		return filepath.Join(vaultDir, ".credentials.json")
	case types.RuntimeAntigravity:
		return filepath.Join(vaultDir, "keychain-antigravity.dat")
	default:
		return filepath.Join(vaultDir, "auth.json")
	}
}

// ProfileGuardFilePath returns the immutable guard copy path for protecting against in-place symlink overwrites.
func ProfileGuardFilePath(rt types.AgentRuntimeID, vaultDir string) string {
	return ProfileAuthFilePath(rt, vaultDir) + ".guard"
}

// RestoreProfileFromGuard restores a profile's vault auth file from its guard backup (used if an in-place write overwrote the symlink target with another account).
func RestoreProfileFromGuard(rt types.AgentRuntimeID, vaultDir string) error {
	guardPath := ProfileGuardFilePath(rt, vaultDir)
	raw, err := os.ReadFile(guardPath)
	if err != nil {
		return err
	}
	return atomicWriteFile(ProfileAuthFilePath(rt, vaultDir), raw, 0o600)
}

// IsSymlinkTo checks whether linkPath is a symlink resolving to targetPath.
func IsSymlinkTo(linkPath, targetPath string) bool {
	fi, err := os.Lstat(linkPath)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return false
	}
	dest, err := os.Readlink(linkPath)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(filepath.Dir(linkPath), dest)
	}
	return filepath.Clean(dest) == filepath.Clean(targetPath)
}

// IsHostAuthSymlink reports whether the host auth file for rt is currently a symlink.
func IsHostAuthSymlink(rt types.AgentRuntimeID, homeDir string) (bool, string) {
	p, err := HostAuthFilePath(rt, homeDir)
	if err != nil {
		return false, ""
	}
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return false, ""
	}
	dest, err := os.Readlink(p)
	if err != nil {
		return true, ""
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(filepath.Dir(p), dest)
	}
	return true, filepath.Clean(dest)
}

// HostCredentialInfo inspects the current host/main-app credentials without mutating anything.
func HostCredentialInfo(rt types.AgentRuntimeID, homeDir string) VaultCaptureResult {
	home, err := resolveHome(homeDir)
	if err != nil {
		return VaultCaptureResult{}
	}
	useKeychain := homeDir == "" && runtime.GOOS == "darwin"

	switch rt {
	case types.RuntimeCodex:
		raw, err := os.ReadFile(filepath.Join(home, ".codex", "auth.json"))
		if err != nil || len(raw) == 0 {
			return VaultCaptureResult{}
		}
		acc, billing := parseCodexAuthBytes(raw)
		return VaultCaptureResult{
			Captured:    true,
			Account:     acc,
			Billing:     billing,
			Fingerprint: sha256Hex(raw),
		}

	case types.RuntimeClaudeCode:
		var parts [][]byte
		if raw, err := os.ReadFile(filepath.Join(home, ".claude", ".credentials.json")); err == nil && len(raw) > 0 {
			parts = append(parts, raw)
		}
		if useKeychain {
			if kc := readDarwinKeychain(claudeKeychainService); len(kc) > 0 {
				parts = append(parts, kc)
			}
		}
		acc, oauthRaw := readClaudeOAuthAccount(filepath.Join(home, ".claude.json"))
		if len(oauthRaw) > 0 {
			parts = append(parts, oauthRaw)
		}
		if len(parts) == 0 {
			return VaultCaptureResult{}
		}
		return VaultCaptureResult{
			Captured:    true,
			Account:     acc,
			Billing:     types.BillingSubscription,
			Fingerprint: sha256Hex(parts...),
		}

	case types.RuntimeOpenCode:
		authPath := openCodeHostAuthPath(home)
		raw, err := os.ReadFile(authPath)
		if err != nil || len(raw) == 0 {
			return VaultCaptureResult{}
		}
		return VaultCaptureResult{
			Captured:    true,
			Billing:     types.BillingProvider,
			Fingerprint: sha256Hex(raw),
		}

	case types.RuntimeAntigravity:
		creds := readAntigravityHostCredentials(home, useKeychain)
		if len(creds.UnifiedRaw) > 0 {
			return VaultCaptureResult{
				Captured:    true,
				Account:     parseAntigravityKeychainEmail(creds.UnifiedRaw),
				Billing:     types.BillingSubscription,
				Fingerprint: sha256Hex(creds.UnifiedRaw),
			}
		}
		var parts [][]byte
		if len(creds.MainRaw) > 0 {
			parts = append(parts, creds.MainRaw)
		}
		if len(creds.AcpRaw) > 0 {
			parts = append(parts, creds.AcpRaw)
		}
		if len(parts) == 0 {
			return VaultCaptureResult{ReadError: creds.ReadError}
		}
		acc := parseAntigravityKeychainEmail(creds.MainRaw)
		if acc == "" {
			acc = parseAntigravityKeychainEmail(creds.AcpRaw)
		}
		return VaultCaptureResult{
			Captured:    true,
			Account:     acc,
			Billing:     types.BillingSubscription,
			Fingerprint: sha256Hex(parts...),
		}

	default:
		return VaultCaptureResult{}
	}
}

// CaptureHostCredentials copies the current host/main-app credentials for rt into vaultDir.
func CaptureHostCredentials(rt types.AgentRuntimeID, vaultDir, homeDir string) (VaultCaptureResult, error) {
	if !SupportsHostVault(rt) {
		return VaultCaptureResult{}, fmt.Errorf("host credential capture is not supported for %s", rt)
	}
	home, err := resolveHome(homeDir)
	if err != nil {
		return VaultCaptureResult{}, err
	}
	if err := os.MkdirAll(vaultDir, 0o700); err != nil {
		return VaultCaptureResult{}, err
	}
	useKeychain := homeDir == "" && runtime.GOOS == "darwin"

	switch rt {
	case types.RuntimeCodex:
		src := filepath.Join(home, ".codex", "auth.json")
		raw, err := os.ReadFile(src)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return VaultCaptureResult{}, errors.New("no active Codex login found (~/.codex/auth.json)")
			}
			return VaultCaptureResult{}, err
		}
		if err := atomicWriteFile(ProfileAuthFilePath(rt, vaultDir), raw, 0o600); err != nil {
			return VaultCaptureResult{}, err
		}
		_ = atomicWriteFile(ProfileGuardFilePath(rt, vaultDir), raw, 0o600)
		acc, billing := parseCodexAuthBytes(raw)
		return VaultCaptureResult{
			Captured:    true,
			Account:     acc,
			Billing:     billing,
			Fingerprint: sha256Hex(raw),
		}, nil

	case types.RuntimeClaudeCode:
		var parts [][]byte
		credPath := filepath.Join(home, ".claude", ".credentials.json")
		if raw, err := os.ReadFile(credPath); err == nil && len(raw) > 0 {
			if err := atomicWriteFile(ProfileAuthFilePath(rt, vaultDir), raw, 0o600); err != nil {
				return VaultCaptureResult{}, err
			}
			_ = atomicWriteFile(ProfileGuardFilePath(rt, vaultDir), raw, 0o600)
			parts = append(parts, raw)
		}
		if useKeychain {
			if kc := readDarwinKeychain(claudeKeychainService); len(kc) > 0 {
				if err := atomicWriteFile(filepath.Join(vaultDir, "keychain-credentials.json"), kc, 0o600); err != nil {
					return VaultCaptureResult{}, err
				}
				// Also mirror into .credentials.json so token limits & symlink work consistently
				_ = atomicWriteFile(ProfileAuthFilePath(rt, vaultDir), kc, 0o600)
				_ = atomicWriteFile(ProfileGuardFilePath(rt, vaultDir), kc, 0o600)
				parts = append(parts, kc)
			}
		}
		acc, oauthRaw := readClaudeOAuthAccount(filepath.Join(home, ".claude.json"))
		if len(oauthRaw) > 0 {
			_ = atomicWriteFile(filepath.Join(vaultDir, "oauth-account.json"), oauthRaw, 0o600)
			parts = append(parts, oauthRaw)
		}
		if len(parts) == 0 {
			return VaultCaptureResult{}, errors.New("no active Claude Code login found")
		}
		return VaultCaptureResult{
			Captured:    true,
			Account:     acc,
			Billing:     types.BillingSubscription,
			Fingerprint: sha256Hex(parts...),
		}, nil

	case types.RuntimeOpenCode:
		src := openCodeHostAuthPath(home)
		raw, err := os.ReadFile(src)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return VaultCaptureResult{}, errors.New("no active OpenCode login found (~/.local/share/opencode/auth.json)")
			}
			return VaultCaptureResult{}, err
		}
		if err := atomicWriteFile(ProfileAuthFilePath(rt, vaultDir), raw, 0o600); err != nil {
			return VaultCaptureResult{}, err
		}
		_ = atomicWriteFile(ProfileGuardFilePath(rt, vaultDir), raw, 0o600)
		return VaultCaptureResult{
			Captured:    true,
			Billing:     types.BillingProvider,
			Fingerprint: sha256Hex(raw),
		}, nil

	case types.RuntimeAntigravity:
		creds := readAntigravityHostCredentials(home, useKeychain)
		var parts [][]byte
		if len(creds.UnifiedRaw) > 0 {
			unifiedPath := filepath.Join(vaultDir, agyUnifiedVaultFile)
			if err := atomicWriteFile(unifiedPath, creds.UnifiedRaw, 0o600); err != nil {
				return VaultCaptureResult{}, err
			}
			_ = atomicWriteFile(unifiedPath+".guard", creds.UnifiedRaw, 0o600)
		}
		if len(creds.MainRaw) > 0 {
			if err := atomicWriteFile(ProfileAuthFilePath(rt, vaultDir), creds.MainRaw, 0o600); err != nil {
				return VaultCaptureResult{}, err
			}
			_ = atomicWriteFile(ProfileGuardFilePath(rt, vaultDir), creds.MainRaw, 0o600)
			parts = append(parts, creds.MainRaw)
		}
		if len(creds.AcpRaw) > 0 {
			acpPath := filepath.Join(vaultDir, "keychain-antigravity-acp.dat")
			if err := atomicWriteFile(acpPath, creds.AcpRaw, 0o600); err != nil {
				return VaultCaptureResult{}, err
			}
			_ = atomicWriteFile(acpPath+".guard", creds.AcpRaw, 0o600)
			parts = append(parts, creds.AcpRaw)
		}
		if len(creds.UnifiedRaw) > 0 {
			return VaultCaptureResult{
				Captured:    true,
				Account:     parseAntigravityKeychainEmail(creds.UnifiedRaw),
				Billing:     types.BillingSubscription,
				Fingerprint: sha256Hex(creds.UnifiedRaw),
			}, nil
		}
		if len(parts) == 0 {
			return VaultCaptureResult{}, errors.New("no active Antigravity login found in keychain")
		}
		acc := parseAntigravityKeychainEmail(creds.MainRaw)
		if acc == "" {
			acc = parseAntigravityKeychainEmail(creds.AcpRaw)
		}
		return VaultCaptureResult{
			Captured:    true,
			Account:     acc,
			Billing:     types.BillingSubscription,
			Fingerprint: sha256Hex(parts...),
		}, nil

	default:
		return VaultCaptureResult{}, fmt.Errorf("host credential capture is not supported for %s", rt)
	}
}

// LinkProfileToHost atomically symlinks the host auth file to the profile's vault file
// so the main app and CLI share the same workspace while using this profile's isolated credentials.
func LinkProfileToHost(rt types.AgentRuntimeID, vaultDir, homeDir string) error {
	if !SupportsHostVault(rt) || vaultDir == "" {
		return nil
	}
	home, err := resolveHome(homeDir)
	if err != nil {
		return err
	}
	hostPath, err := HostAuthFilePath(rt, homeDir)
	if err != nil {
		return err
	}
	targetPath := ProfileAuthFilePath(rt, vaultDir)
	useKeychain := homeDir == "" && runtime.GOOS == "darwin"

	switch rt {
	case types.RuntimeCodex, types.RuntimeOpenCode:
		if _, err := os.Stat(targetPath); err != nil {
			return fmt.Errorf("no saved credential file in vault: %w", err)
		}
		return atomicSymlinkOrCopy(targetPath, hostPath)

	case types.RuntimeClaudeCode:
		linkedAny := false
		if _, err := os.Stat(targetPath); err == nil {
			if err := atomicSymlinkOrCopy(targetPath, hostPath); err != nil {
				return err
			}
			linkedAny = true
		}
		if useKeychain {
			if kc, err := os.ReadFile(filepath.Join(vaultDir, "keychain-credentials.json")); err == nil && len(kc) > 0 {
				if err := writeDarwinKeychain(claudeKeychainService, kc); err != nil {
					return err
				}
				linkedAny = true
			}
		}
		if oauthRaw, err := os.ReadFile(filepath.Join(vaultDir, "oauth-account.json")); err == nil && len(oauthRaw) > 0 {
			_ = writeClaudeOAuthAccount(filepath.Join(home, ".claude.json"), oauthRaw)
			linkedAny = true
		}
		if !linkedAny {
			return errors.New("no Claude Code credential files found in vault")
		}
		return nil

	case types.RuntimeAntigravity:
		unifiedPath := filepath.Join(vaultDir, agyUnifiedVaultFile)
		unifiedRaw, _ := os.ReadFile(unifiedPath)
		mainRaw, _ := os.ReadFile(targetPath)
		acpRaw, _ := os.ReadFile(filepath.Join(vaultDir, "keychain-antigravity-acp.dat"))
		if len(unifiedRaw) == 0 && len(mainRaw) == 0 && len(acpRaw) == 0 {
			return errors.New("no Antigravity credentials found in vault")
		}
		if useKeychain {
			if len(unifiedRaw) > 0 {
				if isLegacyAntigravityPayload(unifiedRaw) {
					return errors.New("saved Antigravity snapshot uses a legacy OAuth client that cannot refresh unified sessions; please sign in again on this account")
				}
				if err := darwinKeychainWriteAccount(agyKeychainService, agyKeychainUnifiedAccount, unifiedRaw); err != nil {
					return fmt.Errorf("write antigravity-unified keychain: %w", err)
				}
				_ = ensureAntigravityUnifiedMarker(home)
				if len(mainRaw) > 0 {
					_ = darwinKeychainWriteAccount(agyKeychainService, agyKeychainAccount, mainRaw)
				} else {
					darwinKeychainDeleteAccount(agyKeychainService, agyKeychainAccount)
				}
				if len(acpRaw) > 0 {
					_ = darwinKeychainWriteAccount(agyKeychainService, agyKeychainAcpAccount, acpRaw)
				} else {
					darwinKeychainDeleteAccount(agyKeychainService, agyKeychainAcpAccount)
				}
				return nil
			}
			// Legacy snapshot (captured before Antigravity migrated to antigravity-unified):
			// do NOT promote legacy OAuth tokens into antigravity-unified — they belong to a different
			// OAuth client and fail token refresh with oauth2 "unauthorized_client", logging Antigravity out.
			if hostUsesAntigravityUnified(home) {
				return errors.New("saved Antigravity snapshot is legacy-only and incompatible with unified auth; please sign in again on this account")
			}
			darwinKeychainDeleteAccount(agyKeychainService, agyKeychainUnifiedAccount)
			if len(mainRaw) > 0 {
				if err := darwinKeychainWriteAccount(agyKeychainService, agyKeychainAccount, mainRaw); err != nil {
					return fmt.Errorf("write antigravity keychain: %w", err)
				}
			}
			if len(acpRaw) > 0 {
				if err := darwinKeychainWriteAccount(agyKeychainService, agyKeychainAcpAccount, acpRaw); err != nil {
					return fmt.Errorf("write antigravity-acp keychain: %w", err)
				}
			} else if len(mainRaw) > 0 {
				// Avoid leaving another profile's stale antigravity-acp credential in Keychain.
				darwinKeychainDeleteAccount(agyKeychainService, agyKeychainAcpAccount)
			}
			return nil
		}
		// Non-keychain / test sandbox fallback: symlink or copy file.
		if len(unifiedRaw) > 0 {
			return atomicSymlinkOrCopy(unifiedPath, hostPath)
		}
		if len(mainRaw) > 0 {
			return atomicSymlinkOrCopy(targetPath, hostPath)
		}
		return nil

	default:
		return nil
	}
}

// PrepareProfileLoginOnHost points the host auth symlink at vaultDir's target file (without deleting any other profile's files)
// so running the CLI login command writes directly into this profile's vault while keeping the shared workspace.
func PrepareProfileLoginOnHost(rt types.AgentRuntimeID, vaultDir, homeDir string) error {
	if !SupportsHostVault(rt) || vaultDir == "" {
		return nil
	}
	home, err := resolveHome(homeDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(vaultDir, 0o700); err != nil {
		return err
	}
	targetPath := ProfileAuthFilePath(rt, vaultDir)
	if rt == types.RuntimeAntigravity {
		// Never delete the live Antigravity host keychain before running `agy login`:
		// Antigravity Desktop shares `gemini / antigravity-unified` and immediately signs out
		// (canceling active tasks and Remote Control) if that entry disappears, and does not
		// auto-recover when a token is written back later. `agy login` initiates a fresh
		// OAuth flow even while an existing account is signed in and updates the keychain in place
		// (unlike `agy acp --login`, which refuses when a unified session is active).
		return nil
	}
	hostPath, err := HostAuthFilePath(rt, homeDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(hostPath), 0o700); err != nil {
		return err
	}
	// Point hostPath -> targetPath via atomic symlink. Even if targetPath doesn't exist yet,
	// Unix symlinks allow writing through the link or replacing cleanly.
	_ = atomicSymlink(targetPath, hostPath)

	// If logging into a brand-new Claude Code profile on macOS, clear Keychain & oauthAccount so CLI prompts fresh login.
	if rt == types.RuntimeClaudeCode {
		if _, err := os.Stat(filepath.Join(vaultDir, "keychain-credentials.json")); errors.Is(err, os.ErrNotExist) {
			if homeDir == "" && runtime.GOOS == "darwin" {
				deleteDarwinKeychain(claudeKeychainService)
			}
			_ = removeClaudeOAuthAccount(filepath.Join(home, ".claude.json"))
		}
	}
	return nil
}

// ClearHostAndProfileCredentials removes credentials from BOTH the profile vault and (if active) the host/main app.
func ClearHostAndProfileCredentials(rt types.AgentRuntimeID, vaultDir string, clearHost bool, homeDir string) {
	if vaultDir != "" {
		_ = os.Remove(ProfileAuthFilePath(rt, vaultDir))
		_ = os.Remove(ProfileGuardFilePath(rt, vaultDir))
		_ = os.Remove(filepath.Join(vaultDir, "keychain-credentials.json"))
		_ = os.Remove(filepath.Join(vaultDir, "oauth-account.json"))
		_ = os.Remove(filepath.Join(vaultDir, agyUnifiedVaultFile))
		_ = os.Remove(filepath.Join(vaultDir, agyUnifiedVaultFile+".guard"))
		_ = os.Remove(filepath.Join(vaultDir, "keychain-antigravity-acp.dat"))
		_ = os.Remove(filepath.Join(vaultDir, "keychain-antigravity-acp.dat.guard"))
	}
	if !clearHost || !SupportsHostVault(rt) {
		return
	}
	home, err := resolveHome(homeDir)
	if err != nil {
		return
	}
	if hostPath, err := HostAuthFilePath(rt, homeDir); err == nil {
		_ = os.Remove(hostPath)
	}
	if rt == types.RuntimeClaudeCode {
		if homeDir == "" && runtime.GOOS == "darwin" {
			deleteDarwinKeychain(claudeKeychainService)
		}
		_ = removeClaudeOAuthAccount(filepath.Join(home, ".claude.json"))
	}
	if rt == types.RuntimeAntigravity {
		if homeDir == "" && runtime.GOOS == "darwin" {
			darwinKeychainDeleteAccount(agyKeychainService, agyKeychainUnifiedAccount)
			darwinKeychainDeleteAccount(agyKeychainService, agyKeychainAccount)
			darwinKeychainDeleteAccount(agyKeychainService, agyKeychainAcpAccount)
		}
	}
}

// ExtractCodexAccountFromEnv reads the email/account from CODEX_HOME/auth.json or ~/.codex/auth.json.
func ExtractCodexAccountFromEnv(env map[string]string) string {
	codexHome := strings.TrimSpace(env["CODEX_HOME"])
	if codexHome == "" {
		if home, err := os.UserHomeDir(); err == nil {
			codexHome = filepath.Join(home, ".codex")
		}
	}
	if codexHome == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(codexHome, "auth.json"))
	if err != nil {
		return ""
	}
	acc, _ := parseCodexAuthBytes(raw)
	return acc
}

func parseCodexAuthBytes(raw []byte) (string, types.AgentRuntimeBilling) {
	var parsed struct {
		AuthMode     string `json:"auth_mode"`
		OpenAIAPIKey string `json:"OPENAI_API_KEY"`
		Tokens       *struct {
			IDToken string `json:"id_token"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", types.BillingUnknown
	}
	billing := types.BillingUnknown
	if parsed.OpenAIAPIKey != "" || strings.EqualFold(parsed.AuthMode, "apikey") {
		billing = types.BillingAPIKey
	} else if parsed.Tokens != nil && parsed.Tokens.IDToken != "" {
		billing = types.BillingSubscription
	}
	if parsed.Tokens != nil && parsed.Tokens.IDToken != "" {
		if email := extractJWTEmail(parsed.Tokens.IDToken); email != "" {
			return email, billing
		}
	}
	return "", billing
}

func extractJWTEmail(jwtToken string) string {
	parts := strings.Split(jwtToken, ".")
	if len(parts) < 2 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Email string `json:"email"`
		Sub   string `json:"sub"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}
	if claims.Email != "" {
		return claims.Email
	}
	return claims.Sub
}

func readClaudeOAuthAccount(claudeJSONPath string) (string, []byte) {
	raw, err := os.ReadFile(claudeJSONPath)
	if err != nil {
		return "", nil
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", nil
	}
	oauthRaw, ok := doc["oauthAccount"]
	if !ok || len(oauthRaw) == 0 || string(oauthRaw) == "null" {
		return "", nil
	}
	var info struct {
		EmailAddress string `json:"emailAddress"`
		Email        string `json:"email"`
	}
	_ = json.Unmarshal(oauthRaw, &info)
	acc := info.EmailAddress
	if acc == "" {
		acc = info.Email
	}
	return acc, oauthRaw
}

func writeClaudeOAuthAccount(claudeJSONPath string, oauthRaw []byte) error {
	doc := make(map[string]json.RawMessage)
	if raw, err := os.ReadFile(claudeJSONPath); err == nil {
		_ = json.Unmarshal(raw, &doc)
	}
	doc["oauthAccount"] = json.RawMessage(oauthRaw)
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	return atomicWriteFile(claudeJSONPath, out, 0o600)
}

func removeClaudeOAuthAccount(claudeJSONPath string) error {
	raw, err := os.ReadFile(claudeJSONPath)
	if err != nil {
		return nil
	}
	doc := make(map[string]json.RawMessage)
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	if _, ok := doc["oauthAccount"]; !ok {
		return nil
	}
	delete(doc, "oauthAccount")
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	return atomicWriteFile(claudeJSONPath, out, 0o600)
}

func openCodeHostAuthPath(home string) string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" && home == "" {
		return filepath.Join(xdg, "opencode", "auth.json")
	}
	return filepath.Join(home, ".local", "share", "opencode", "auth.json")
}

func readDarwinKeychain(service string) []byte {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", service, "-w").Output()
	if err != nil {
		return nil
	}
	return []byte(strings.TrimSpace(string(out)))
}

func readDarwinKeychainAccount(service, account string) []byte {
	raw, err := darwinKeychainReadAccountErr(service, account)
	if err != nil {
		return nil
	}
	return raw
}

func readDarwinKeychainAccountErr(service, account string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", service, "-a", account, "-w").Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 44 {
			return nil, errKeychainItemNotFound
		}
		return nil, err
	}
	return []byte(strings.TrimSpace(string(out))), nil
}

func writeDarwinKeychain(service string, secret []byte) error {
	account := os.Getenv("USER")
	if account == "" {
		account = "default"
	}
	return writeDarwinKeychainAccount(service, account, secret)
}

func writeDarwinKeychainAccount(service, account string, secret []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/security", "add-generic-password", "-U", "-a", account, "-s", service, "-w", string(secret))
	return cmd.Run()
}

func deleteDarwinKeychain(service string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "/usr/bin/security", "delete-generic-password", "-s", service).Run()
}

func deleteDarwinKeychainAccount(service, account string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "/usr/bin/security", "delete-generic-password", "-s", service, "-a", account).Run()
}

type antigravityHostCreds struct {
	UnifiedRaw []byte
	MainRaw    []byte
	AcpRaw     []byte
	ReadError  bool
}

func readAntigravityHostCredentials(home string, useKeychain bool) antigravityHostCreds {
	if useKeychain {
		var creds antigravityHostCreds
		var errUnified, errMain, errAcp error
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			creds.UnifiedRaw, errUnified = darwinKeychainReadAccountErr(agyKeychainService, agyKeychainUnifiedAccount)
		}()
		go func() {
			defer wg.Done()
			creds.MainRaw, errMain = darwinKeychainReadAccountErr(agyKeychainService, agyKeychainAccount)
		}()
		go func() {
			defer wg.Done()
			creds.AcpRaw, errAcp = darwinKeychainReadAccountErr(agyKeychainService, agyKeychainAcpAccount)
		}()
		wg.Wait()
		for _, err := range []error{errUnified, errMain, errAcp} {
			if err != nil && !errors.Is(err, errKeychainItemNotFound) {
				creds.ReadError = true
				break
			}
		}
		return creds
	}
	// Non-keychain / test sandbox fallback
	var creds antigravityHostCreds
	if raw, err := os.ReadFile(filepath.Join(home, ".gemini", "antigravity-cli", ".keychain-antigravity-unified.dat")); err == nil && len(raw) > 0 {
		creds.UnifiedRaw = raw
	}
	if raw, err := os.ReadFile(filepath.Join(home, ".gemini", "antigravity-cli", ".keychain-antigravity.dat")); err == nil && len(raw) > 0 {
		creds.MainRaw = raw
	}
	return creds
}

func hasAntigravityVaultSnapshot(vaultDir string) bool {
	if _, err := os.Stat(filepath.Join(vaultDir, agyUnifiedVaultFile)); err == nil {
		return true
	}
	if _, err := os.Stat(ProfileAuthFilePath(types.RuntimeAntigravity, vaultDir)); err == nil {
		return true
	}
	return false
}

func hostUsesAntigravityUnified(home string) bool {
	if len(darwinKeychainReadAccount(agyKeychainService, agyKeychainUnifiedAccount)) > 0 {
		return true
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", agyUnifiedSessionMarker)); err == nil {
		return true
	}
	return false
}

func ensureAntigravityUnifiedMarker(home string) error {
	markerPath := filepath.Join(home, ".gemini", agyUnifiedSessionMarker)
	if _, err := os.Stat(markerPath); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(markerPath), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(markerPath, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

// isLegacyAntigravityPayload detects Antigravity keychain payloads issued by the legacy OAuth client
// (which include token.expires_in or lack unified=true) so we never write them into antigravity-unified
// where refresh fails with oauth2 "unauthorized_client".
func isLegacyAntigravityPayload(raw []byte) bool {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return false
	}
	const prefix = "go-keyring-base64:"
	var payload []byte
	if strings.HasPrefix(s, prefix) {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, prefix))
		if err != nil {
			return false
		}
		payload = decoded
	} else {
		payload = []byte(s)
	}
	var doc struct {
		Unified bool                   `json:"unified"`
		Token   map[string]interface{} `json:"token"`
	}
	if err := json.Unmarshal(payload, &doc); err != nil {
		return false
	}
	if !doc.Unified {
		return true
	}
	if doc.Token != nil {
		if _, hasExpiresIn := doc.Token["expires_in"]; hasExpiresIn {
			return true
		}
	}
	return false
}

// parseAntigravityKeychainEmail extracts id_token_email (or email) from a go-keyring-base64 or raw JSON payload.
func parseAntigravityKeychainEmail(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return ""
	}
	var payload []byte
	const prefix = "go-keyring-base64:"
	if strings.HasPrefix(s, prefix) {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, prefix))
		if err != nil {
			return ""
		}
		payload = decoded
	} else {
		payload = []byte(s)
	}
	var doc struct {
		IDTokenEmail string `json:"id_token_email"`
		Email        string `json:"email"`
		Account      string `json:"account"`
	}
	if err := json.Unmarshal(payload, &doc); err != nil {
		return ""
	}
	if doc.IDTokenEmail != "" {
		return doc.IDTokenEmail
	}
	if doc.Email != "" {
		return doc.Email
	}
	return doc.Account
}

func atomicSymlink(target, linkPath string) error {
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o700); err != nil {
		return err
	}
	if IsSymlinkTo(linkPath, target) {
		return nil
	}
	tmpLink := fmt.Sprintf("%s.%s.lnk", linkPath, randomHex(6))
	if err := os.Symlink(target, tmpLink); err != nil {
		return err
	}
	if err := os.Rename(tmpLink, linkPath); err != nil {
		_ = os.Remove(tmpLink)
		return err
	}
	return nil
}

func atomicSymlinkOrCopy(target, linkPath string) error {
	if err := atomicSymlink(target, linkPath); err == nil {
		return nil
	}
	// Fallback for Windows without symlink privilege: atomic copy
	raw, err := os.ReadFile(target)
	if err != nil {
		return err
	}
	return atomicWriteFile(linkPath, raw, 0o600)
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%s.tmp", path, randomHex(6))
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func sha256Hex(chunks ...[]byte) string {
	h := sha256.New()
	for _, c := range chunks {
		h.Write(c)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
