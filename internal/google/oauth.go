package google

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/syncutil"
)

const (
	DefaultAuthURI        = "https://accounts.google.com/o/oauth2/v2/auth"
	DefaultTokenURI       = "https://oauth2.googleapis.com/token"
	CalendarReadonlyScope = "https://www.googleapis.com/auth/calendar.readonly"
	tokenRefreshMargin    = 2 * time.Minute
	authCallbackTimeout   = 3 * time.Minute
)

type OAuthClientCredentials struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	AuthURI      string `json:"auth_uri,omitempty"`
	TokenURI     string `json:"token_uri,omitempty"`
}

type Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Expiry       time.Time `json:"expiry,omitempty"`
	AccountEmail string    `json:"account_email,omitempty"`
}

type credentialsFile struct {
	Installed *OAuthClientCredentials `json:"installed,omitempty"`
	Web       *OAuthClientCredentials `json:"web,omitempty"`
	OAuthClientCredentials
}

type tokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int64  `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func LoadCredentials(path string) (OAuthClientCredentials, error) {
	var creds OAuthClientCredentials
	if strings.TrimSpace(path) != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return creds, fmt.Errorf("read Google OAuth credentials: %w", err)
		}
		var file credentialsFile
		if err := json.Unmarshal(data, &file); err != nil {
			return creds, fmt.Errorf("parse Google OAuth credentials: %w", err)
		}
		switch {
		case file.Installed != nil && file.Installed.ClientID != "":
			creds = *file.Installed
		case file.Web != nil && file.Web.ClientID != "":
			creds = *file.Web
		default:
			creds = file.OAuthClientCredentials
		}
	} else {
		creds.ClientID = strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_ID"))
		creds.ClientSecret = strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_SECRET"))
	}

	if creds.ClientID == "" {
		return creds, errors.New("missing Google OAuth client_id")
	}
	if creds.AuthURI == "" {
		creds.AuthURI = DefaultAuthURI
	}
	if creds.TokenURI == "" {
		creds.TokenURI = DefaultTokenURI
	}
	return creds, nil
}

func TokenPath(stateDir, accountEmail string) string {
	norm := strings.ToLower(strings.TrimSpace(accountEmail))
	sum := sha256.Sum256([]byte(norm))
	return filepath.Join(stateDir, "tokens", hex.EncodeToString(sum[:16])+".json")
}

func SaveToken(stateDir string, token *Token) error {
	if token == nil {
		return errors.New("nil token")
	}
	path := TokenPath(stateDir, token.AccountEmail)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create token directory: %w", err)
	}
	data, err := json.MarshalIndent(token, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal token: %w", err)
	}
	if err := writeAtomicFile(path, data); err != nil {
		return fmt.Errorf("write token file: %w", err)
	}
	return nil
}

func LoadToken(stateDir, accountEmail string) (*Token, error) {
	path := TokenPath(stateDir, accountEmail)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var token Token
	if err := json.Unmarshal(data, &token); err != nil {
		return nil, fmt.Errorf("parse token file: %w", err)
	}
	return &token, nil
}

func AuthorizeAccount(ctx context.Context, creds OAuthClientCredentials, accountEmail string, stateDir string, openBrowser func(url string) error) (*Token, error) {
	if creds.AuthURI == "" {
		creds.AuthURI = DefaultAuthURI
	}
	if creds.TokenURI == "" {
		creds.TokenURI = DefaultTokenURI
	}
	if creds.ClientID == "" {
		return nil, errors.New("missing Google OAuth client_id")
	}
	if _, err := validateTokenURI(creds.TokenURI); err != nil {
		return nil, err
	}

	state, err := randomURLToken(32)
	if err != nil {
		return nil, fmt.Errorf("generate oauth state: %w", err)
	}
	verifier, err := randomURLToken(32)
	if err != nil {
		return nil, fmt.Errorf("generate PKCE verifier: %w", err)
	}
	challengeSum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("start loopback callback listener: %w", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)

	type callbackResult struct {
		code  string
		state string
		err   string
	}
	resultCh := make(chan callbackResult, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		gotState := q.Get("state")
		if subtle.ConstantTimeCompare([]byte(gotState), []byte(state)) != 1 {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "<html><body><h1>Invalid OAuth state</h1><p>You may close this window.</p></body></html>")
			return
		}
		gotErr := q.Get("error")
		gotCode := q.Get("code")
		if gotErr == "" && gotCode == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "<html><body><h1>Missing authorization code</h1><p>You may close this window.</p></body></html>")
			return
		}
		res := callbackResult{
			code:  gotCode,
			state: gotState,
			err:   gotErr,
		}
		select {
		case resultCh <- res:
		default:
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if res.err != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "<html><body><h1>Authorization failed</h1><p>You may close this window.</p></body></html>")
			return
		}
		_, _ = io.WriteString(w, "<html><body><h1>Authorization complete</h1><p>You may close this window.</p></body></html>")
	})

	server := &http.Server{Handler: mux}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(shutCtx)
	}()

	go func() {
		_ = server.Serve(listener)
	}()

	authURL, err := buildAuthURL(creds, redirectURI, accountEmail, state, challenge)
	if err != nil {
		return nil, err
	}

	if openBrowser == nil {
		return nil, errors.New("openBrowser callback is nil")
	}
	if err := openBrowser(authURL); err != nil {
		return nil, fmt.Errorf("open browser for OAuth: %w", err)
	}

	timer := time.NewTimer(authCallbackTimeout)
	defer timer.Stop()

	var cb callbackResult
	select {
	case cb = <-resultCh:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errors.New("timed out waiting for OAuth callback")
	}

	if cb.err != "" {
		return nil, fmt.Errorf("OAuth authorization error: %s", cb.err)
	}
	if subtle.ConstantTimeCompare([]byte(cb.state), []byte(state)) != 1 {
		return nil, errors.New("OAuth state mismatch")
	}
	if cb.code == "" {
		return nil, errors.New("OAuth callback missing authorization code")
	}

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {cb.code},
		"redirect_uri":  {redirectURI},
		"client_id":     {creds.ClientID},
		"code_verifier": {verifier},
	}
	if creds.ClientSecret != "" {
		form.Set("client_secret", creds.ClientSecret)
	}

	tokResp, err := postTokenRequest(ctx, nil, creds.TokenURI, form)
	if err != nil {
		return nil, fmt.Errorf("exchange authorization code: %w", err)
	}

	tokenType := tokResp.TokenType
	if tokenType == "" {
		tokenType = "Bearer"
	}
	token := &Token{
		AccessToken:  tokResp.AccessToken,
		RefreshToken: tokResp.RefreshToken,
		TokenType:    tokenType,
		AccountEmail: accountEmail,
	}
	if tokResp.ExpiresIn > 0 {
		token.Expiry = time.Now().Add(time.Duration(tokResp.ExpiresIn) * time.Second)
	}

	if err := SaveToken(stateDir, token); err != nil {
		return nil, err
	}
	return token, nil
}

type tokenHTTPError struct {
	StatusCode       int
	ErrorCode        string
	ErrorDescription string
}

func (e *tokenHTTPError) Error() string {
	if e.ErrorDescription != "" {
		return fmt.Sprintf("token endpoint HTTP %d: %s (%s)", e.StatusCode, e.ErrorCode, e.ErrorDescription)
	}
	if e.ErrorCode != "" {
		return fmt.Sprintf("token endpoint HTTP %d: %s", e.StatusCode, e.ErrorCode)
	}
	return fmt.Sprintf("token endpoint HTTP %d", e.StatusCode)
}

func isOAuthAuthError(err error) bool {
	var httpErr *tokenHTTPError
	if !errors.As(err, &httpErr) {
		return false
	}
	if httpErr.StatusCode != http.StatusBadRequest && httpErr.StatusCode != http.StatusUnauthorized {
		return false
	}
	switch httpErr.ErrorCode {
	case "invalid_grant", "unauthorized_client", "invalid_client":
		return true
	default:
		return false
	}
}

var (
	tokenMuMapGuard sync.Mutex
	tokenMuMap      = make(map[string]*sync.Mutex)
)

func accountTokenMutex(accountEmail string) *sync.Mutex {
	norm := strings.ToLower(strings.TrimSpace(accountEmail))
	tokenMuMapGuard.Lock()
	defer tokenMuMapGuard.Unlock()
	mu, ok := tokenMuMap[norm]
	if !ok {
		mu = &sync.Mutex{}
		tokenMuMap[norm] = mu
	}
	return mu
}

func withTokenFileLock(ctx context.Context, tokenPath string, fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(tokenPath), 0o700); err != nil {
		return fmt.Errorf("create token directory: %w", err)
	}
	lockPath := tokenPath + ".lock"
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open token lock file: %w", err)
	}
	defer f.Close()
	if err := f.Chmod(0o600); err != nil {
		return fmt.Errorf("chmod token lock file: %w", err)
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return fmt.Errorf("lock token file: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(15 * time.Millisecond):
		}
	}
	defer func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	}()
	return fn()
}

func validateTokenURI(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return nil, errors.New("invalid OAuth token_uri")
	}
	host := u.Hostname()
	switch strings.ToLower(u.Scheme) {
	case "https":
		if syncutil.IsDisallowedRemoteHost(host, true) {
			return nil, fmt.Errorf("OAuth token_uri host %q is not allowed", host)
		}
		return u, nil
	case "http":
		if syncutil.IsLoopbackHost(host) {
			return u, nil
		}
		return nil, fmt.Errorf("OAuth token_uri must use https:// (got http:// for %s)", host)
	default:
		return nil, fmt.Errorf("OAuth token_uri scheme %q is not allowed", u.Scheme)
	}
}

func tokenIsFresh(token *Token) bool {
	return token != nil && token.AccessToken != "" && !token.Expiry.IsZero() && time.Until(token.Expiry) > tokenRefreshMargin
}

func EnsureValidToken(ctx context.Context, creds OAuthClientCredentials, accountEmail string, stateDir string, httpClient *http.Client) (*Token, error) {
	if creds.TokenURI == "" {
		creds.TokenURI = DefaultTokenURI
	}
	token, err := LoadToken(stateDir, accountEmail)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, &syncutil.AuthRequiredError{
				Provider: "google",
				Account:  accountEmail,
				Message:  "Google session expired; re-authenticate",
				Err:      err,
			}
		}
		return nil, fmt.Errorf("load token for %q: %w", accountEmail, err)
	}
	if tokenIsFresh(token) {
		return token, nil
	}

	mu := accountTokenMutex(accountEmail)
	mu.Lock()
	defer mu.Unlock()

	var result *Token
	lockErr := withTokenFileLock(ctx, TokenPath(stateDir, accountEmail), func() error {
		lockedTok, loadErr := LoadToken(stateDir, accountEmail)
		if loadErr != nil {
			if errors.Is(loadErr, os.ErrNotExist) {
				return &syncutil.AuthRequiredError{
					Provider: "google",
					Account:  accountEmail,
					Message:  "Google session expired; re-authenticate",
					Err:      loadErr,
				}
			}
			return fmt.Errorf("load token for %q: %w", accountEmail, loadErr)
		}
		if tokenIsFresh(lockedTok) {
			result = lockedTok
			return nil
		}
		if lockedTok.RefreshToken == "" {
			return &syncutil.AuthRequiredError{
				Provider: "google",
				Account:  accountEmail,
				Message:  "Google session expired; re-authenticate",
				Err:      fmt.Errorf("token for %q expired and no refresh token is available", accountEmail),
			}
		}

		form := url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {lockedTok.RefreshToken},
			"client_id":     {creds.ClientID},
		}
		if creds.ClientSecret != "" {
			form.Set("client_secret", creds.ClientSecret)
		}

		tokResp, reqErr := postTokenRequest(ctx, httpClient, creds.TokenURI, form)
		if reqErr != nil {
			if isOAuthAuthError(reqErr) {
				return &syncutil.AuthRequiredError{
					Provider: "google",
					Account:  accountEmail,
					Message:  "Google session expired; re-authenticate",
					Err:      reqErr,
				}
			}
			return fmt.Errorf("refresh token for %q: %w", accountEmail, reqErr)
		}

		lockedTok.AccessToken = tokResp.AccessToken
		if tokResp.RefreshToken != "" {
			lockedTok.RefreshToken = tokResp.RefreshToken
		}
		if tokResp.TokenType != "" {
			lockedTok.TokenType = tokResp.TokenType
		} else if lockedTok.TokenType == "" {
			lockedTok.TokenType = "Bearer"
		}
		if tokResp.ExpiresIn > 0 {
			lockedTok.Expiry = time.Now().Add(time.Duration(tokResp.ExpiresIn) * time.Second)
		}
		if lockedTok.AccountEmail == "" {
			lockedTok.AccountEmail = accountEmail
		}

		if saveErr := SaveToken(stateDir, lockedTok); saveErr != nil {
			return saveErr
		}
		result = lockedTok
		return nil
	})
	if lockErr != nil {
		return nil, lockErr
	}
	return result, nil
}

func buildAuthURL(creds OAuthClientCredentials, redirectURI, accountEmail, state, challenge string) (string, error) {
	u, err := url.Parse(creds.AuthURI)
	if err != nil {
		return "", fmt.Errorf("invalid auth_uri: %w", err)
	}
	q := u.Query()
	q.Set("client_id", creds.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", CalendarReadonlyScope)
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	if strings.TrimSpace(accountEmail) != "" {
		q.Set("login_hint", strings.TrimSpace(accountEmail))
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func postTokenRequest(ctx context.Context, client *http.Client, tokenURI string, form url.Values) (tokenResponse, error) {
	var parsed tokenResponse
	parsedTokenURI, err := validateTokenURI(tokenURI)
	if err != nil {
		return parsed, err
	}

	var reqClient http.Client
	if client == nil {
		reqClient = *syncutil.NewHardenedHTTPClient(15 * time.Second)
	} else {
		reqClient = *client
		if reqClient.Timeout <= 0 {
			reqClient.Timeout = 15 * time.Second
		}
	}
	prevCheckRedirect := reqClient.CheckRedirect
	reqClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := syncutil.CheckSafeRedirect(parsedTokenURI, req, via); err != nil {
			return err
		}
		if prevCheckRedirect != nil {
			return prevCheckRedirect(req, via)
		}
		return nil
	}

	reqCtx := syncutil.WithAllowLoopback(ctx, syncutil.IsLoopbackHost(parsedTokenURI.Hostname()))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, parsedTokenURI.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return parsed, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := reqClient.Do(req)
	if err != nil {
		return parsed, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		retryAfter := syncutil.ParseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
		return parsed, &syncutil.RateLimitError{
			Provider:   "google",
			RetryAfter: retryAfter,
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("token endpoint rate limited (HTTP %d)", resp.StatusCode),
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return parsed, err
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return parsed, fmt.Errorf("decode token response (status %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || parsed.Error != "" {
		return parsed, &tokenHTTPError{
			StatusCode:       resp.StatusCode,
			ErrorCode:        parsed.Error,
			ErrorDescription: parsed.ErrorDescription,
		}
	}
	if parsed.AccessToken == "" {
		return parsed, errors.New("token response missing access_token")
	}
	return parsed, nil
}

func randomURLToken(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func writeAtomicFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}
