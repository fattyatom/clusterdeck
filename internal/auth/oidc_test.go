package auth

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

type fakeIdP struct {
	t         *testing.T
	srv       *httptest.Server
	key       *rsa.PrivateKey
	challenge string
	nonce     string
	claims    map[string]any
	audience  string
}

func newIdP(t *testing.T) *fakeIdP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIdP{t: t, key: key, audience: "clusterdeck"}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                f.srv.URL,
			"authorization_endpoint":                f.srv.URL + "/authorize",
			"token_endpoint":                        f.srv.URL + "/token",
			"jwks_uri":                              f.srv.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if r.PostForm.Get("code") != "good-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != f.challenge {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		user, pass, _ := r.BasicAuth()
		if user != "clusterdeck" || pass != "s3cret" {
			http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": f.sign()})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIdP) sign() string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: f.key}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
	if err != nil {
		f.t.Fatal(err)
	}
	claims := map[string]any{
		"iss": f.srv.URL, "aud": f.audience, "sub": "123", "nonce": f.nonce,
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		"email": "casey@example.com", "email_verified": true,
	}
	for k, v := range f.claims {
		if v == nil {
			delete(claims, k)
		} else {
			claims[k] = v
		}
	}
	payload, _ := json.Marshal(claims)
	sig, err := signer.Sign(payload)
	if err != nil {
		f.t.Fatal(err)
	}
	out, _ := sig.CompactSerialize()
	return out
}

func newOIDC(t *testing.T, idp *fakeIdP, mut func(*Config)) (*OIDC, *http.ServeMux) {
	cfg := Config{
		IssuerURL: idp.srv.URL, ClientID: "clusterdeck", ClientSecret: "s3cret",
		RedirectURL: "https://deck.example.com/auth/callback",
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if mut != nil {
		mut(&cfg)
	}
	o, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	o.Routes(mux)
	return o, mux
}

func cookie(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no %s cookie in %v", name, rec.Result().Cookies())
	return nil
}

func startLogin(t *testing.T, idp *fakeIdP, mux *http.ServeMux, next string) (*http.Cookie, string) {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/auth/login?next="+url.QueryEscape(next), nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	q := loc.Query()
	if !strings.HasPrefix(loc.String(), idp.srv.URL+"/authorize") || q.Get("client_id") != "clusterdeck" ||
		q.Get("redirect_uri") != "https://deck.example.com/auth/callback" || q.Get("code_challenge_method") != "S256" ||
		!strings.Contains(q.Get("scope"), "openid") {
		t.Fatalf("authorize URL: %s", loc)
	}
	idp.challenge, idp.nonce = q.Get("code_challenge"), q.Get("nonce")
	c := cookie(t, rec, "__Host-clusterdeck_login")
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("login cookie attributes: %+v", c)
	}
	return c, q.Get("state")
}

func callback(mux *http.ServeMux, login *http.Cookie, query string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/auth/callback?"+query, nil)
	if login != nil {
		req.AddCookie(login)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestSignInFlow(t *testing.T) {
	idp := newIdP(t)
	o, mux := newOIDC(t, idp, nil)
	login, state := startLogin(t, idp, mux, "/apps?x=1")

	rec := callback(mux, login, "code=good-code&state="+state)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/apps?x=1" {
		t.Fatalf("callback: %d %s %s", rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	session := cookie(t, rec, "__Host-clusterdeck_session")
	if !session.Secure || !session.HttpOnly {
		t.Fatalf("session cookie attributes: %+v", session)
	}
	if cookie(t, rec, "__Host-clusterdeck_login").MaxAge >= 0 {
		t.Fatal("the login cookie is not cleared")
	}

	req := httptest.NewRequest("GET", "/api/config", nil)
	req.AddCookie(session)
	if got := o.User(req); got != "casey@example.com" {
		t.Fatalf("User = %q", got)
	}

}

func TestCallbackRefusals(t *testing.T) {
	cases := []struct {
		name   string
		claims map[string]any
		query  func(state string) string
		noCook bool
		status int
	}{
		{name: "no login cookie", noCook: true, query: func(s string) string { return "code=good-code&state=" + s }, status: 400},
		{name: "wrong state", query: func(string) string { return "code=good-code&state=other" }, status: 400},
		{name: "idp error", query: func(s string) string { return "error=access_denied&state=" + s }, status: 403},
		{name: "bad code", query: func(s string) string { return "code=bad&state=" + s }, status: 502},
		{name: "wrong nonce", claims: map[string]any{"nonce": "forged"}, query: func(s string) string { return "code=good-code&state=" + s }, status: 403},
		{name: "wrong audience", claims: map[string]any{"aud": "someone-else"}, query: func(s string) string { return "code=good-code&state=" + s }, status: 403},
		{name: "expired token", claims: map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}, query: func(s string) string { return "code=good-code&state=" + s }, status: 403},
		{name: "unverified email", claims: map[string]any{"email_verified": false}, query: func(s string) string { return "code=good-code&state=" + s }, status: 403},
		{name: "no email", claims: map[string]any{"email": nil}, query: func(s string) string { return "code=good-code&state=" + s }, status: 403},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			idp := newIdP(t)
			_, mux := newOIDC(t, idp, nil)
			login, state := startLogin(t, idp, mux, "/")
			idp.claims = tc.claims
			if tc.noCook {
				login = nil
			}
			rec := callback(mux, login, tc.query(state))
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.status, rec.Body)
			}
			for _, c := range rec.Result().Cookies() {
				if c.Name == "__Host-clusterdeck_session" && c.MaxAge > 0 {
					t.Fatal("a session cookie was set")
				}
			}
		})
	}
}

func TestUserClaim(t *testing.T) {
	idp := newIdP(t)
	idp.claims = map[string]any{"preferred_username": "casey", "email_verified": false}
	o, mux := newOIDC(t, idp, func(c *Config) { c.UserClaim = "preferred_username" })
	login, state := startLogin(t, idp, mux, "/")
	rec := callback(mux, login, "code=good-code&state="+state)
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(cookie(t, rec, "__Host-clusterdeck_session"))
	if got := o.User(req); got != "casey" {
		t.Fatalf("User = %q", got)
	}
}

func TestSessionCookie(t *testing.T) {
	idp := newIdP(t)
	now := time.Unix(1_800_000_000, 0)
	o, _ := newOIDC(t, idp, func(c *Config) { c.Now = func() time.Time { return now }; c.SessionTTL = time.Hour })
	other, _ := newOIDC(t, idp, nil)
	valid := o.seal(map[string]any{"u": "casey", "e": now.Add(time.Hour).Unix()})
	body, _, _ := strings.Cut(valid, ".")

	for name, tc := range map[string]struct {
		value string
		want  string
	}{
		"valid":           {valid, "casey"},
		"expired":         {o.seal(map[string]any{"u": "casey", "e": now.Unix()}), ""},
		"tampered body":   {base64.RawURLEncoding.EncodeToString([]byte(`{"u":"admin","e":9999999999}`)) + "." + strings.SplitN(valid, ".", 2)[1], ""},
		"no signature":    {body, ""},
		"other key":       {other.seal(map[string]any{"u": "casey", "e": now.Add(time.Hour).Unix()}), ""},
		"empty user":      {o.seal(map[string]any{"u": "", "e": now.Add(time.Hour).Unix()}), ""},
		"garbage":         {"%%%.%%%", ""},
		"login as a user": {o.seal(loginState{State: "x", Expires: now.Add(time.Hour).Unix()}), ""},
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.AddCookie(&http.Cookie{Name: "__Host-clusterdeck_session", Value: tc.value})
		if got := o.User(req); got != tc.want {
			t.Errorf("%s: User = %q, want %q", name, got, tc.want)
		}
	}
	if o.User(httptest.NewRequest("GET", "/", nil)) != "" {
		t.Error("no cookie gives a user")
	}
}

func TestSharedSessionSecret(t *testing.T) {
	idp := newIdP(t)
	secret := []byte(strings.Repeat("k", 32))
	a, _ := newOIDC(t, idp, func(c *Config) { c.SessionSecret = secret })
	b, _ := newOIDC(t, idp, func(c *Config) { c.SessionSecret = secret })
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "__Host-clusterdeck_session", Value: a.seal(map[string]any{"u": "casey", "e": time.Now().Add(time.Hour).Unix()})})
	if b.User(req) != "casey" {
		t.Fatal("a session from one replica is refused by another with the same secret")
	}
}

func TestLogout(t *testing.T) {
	idp := newIdP(t)
	_, mux := newOIDC(t, idp, nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/auth/logout", nil))
	if rec.Code != 200 || cookie(t, rec, "__Host-clusterdeck_session").MaxAge >= 0 || !strings.Contains(rec.Body.String(), "/auth/login") {
		t.Fatalf("logout: %d %v %s", rec.Code, rec.Result().Cookies(), rec.Body)
	}
}

func TestLogoutPage(t *testing.T) {
	idp := newIdP(t)
	_, mux := newOIDC(t, idp, nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/auth/logout", nil))
	body := rec.Body.String()
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("headers: %v", rec.Header())
	}
	for _, want := range []string{
		`<title>Signed out · clusterdeck</title>`,
		`<meta name="viewport"`,
		`<link rel="stylesheet" href="/auth/signed-out.css">`,
		`<h1>You are signed out</h1>`,
		`<a class="button" href="/auth/login?prompt=login">Sign in again</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("logout page lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "http://") || strings.Contains(body, "https://") {
		t.Errorf("logout page loads an external resource:\n%s", body)
	}
	if strings.Contains(body, "<style") || strings.Contains(body, "style=") {
		t.Errorf("logout page has inline CSS, which the style-src 'self' CSP blocks:\n%s", body)
	}
}

func TestSignedOutStylesheet(t *testing.T) {
	idp := newIdP(t)
	_, mux := newOIDC(t, idp, nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/auth/signed-out.css", nil))
	css := rec.Body.String()
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Fatalf("stylesheet: %d %v", rec.Code, rec.Header())
	}
	for _, want := range []string{".button {", "prefers-color-scheme: dark", "main {"} {
		if !strings.Contains(css, want) {
			t.Errorf("stylesheet lacks %q", want)
		}
	}
}

func TestLoginPrompt(t *testing.T) {
	idp := newIdP(t)
	_, mux := newOIDC(t, idp, nil)
	for query, want := range map[string]string{
		"":                      "",
		"?prompt=login":         "login",
		"?prompt=none":          "",
		"?prompt=consent":       "",
		"?prompt=login+consent": "",
		"?prompt=login&next=/x": "login",
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/auth/login"+query, nil))
		loc, _ := url.Parse(rec.Header().Get("Location"))
		q := loc.Query()
		if rec.Code != http.StatusFound || q.Get("prompt") != want || (want == "" && q.Has("prompt")) {
			t.Errorf("%q: %d prompt=%q, want %q", query, rec.Code, q.Get("prompt"), want)
		}
	}
}

func TestPlainHTTPCookieNames(t *testing.T) {
	idp := newIdP(t)
	_, mux := newOIDC(t, idp, func(c *Config) { c.RedirectURL = "http://localhost:8080/auth/callback" })
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/auth/login", nil))
	if c := cookie(t, rec, "clusterdeck_login"); c.Secure {
		t.Fatal("a plain-http install sets a Secure cookie")
	}
}

func TestUnreachableIssuer(t *testing.T) {
	o, err := New(Config{IssuerURL: "http://127.0.0.1:1", ClientID: "c", ClientSecret: "s", RedirectURL: "https://d.example.com/auth/callback", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	o.Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/auth/login", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestNewValidates(t *testing.T) {
	base := Config{IssuerURL: "https://id.example.com", ClientID: "c", ClientSecret: "s", RedirectURL: "https://d.example.com/auth/callback"}
	for name, mut := range map[string]func(*Config){
		"no issuer":         func(c *Config) { c.IssuerURL = "" },
		"no secret":         func(c *Config) { c.ClientSecret = "" },
		"relative redirect": func(c *Config) { c.RedirectURL = "/auth/callback" },
		"wrong path":        func(c *Config) { c.RedirectURL = "https://d.example.com/callback" },
		"short key":         func(c *Config) { c.SessionSecret = []byte("short") },
	} {
		c := base
		mut(&c)
		if _, err := New(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := New(base); err != nil {
		t.Fatal(err)
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "/",
		"/apps":                  "/apps",
		"/#/apps/x":              "/#/apps/x",
		"//evil.example.com":     "/",
		"https://evil.example":   "/",
		"/\\evil.example.com":    "/",
		"/auth/login":            "/",
		"apps":                   "/",
		"/ok\r\nSet-Cookie: x=y": "/",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
	o := &OIDC{}
	if got := o.LoginURL("//evil"); got != "/auth/login?next=%2F" {
		t.Errorf("LoginURL = %q", got)
	}
}

func slidingOIDC(t *testing.T, now *time.Time) *OIDC {
	t.Helper()
	o, _ := newOIDC(t, newIdP(t), func(c *Config) {
		c.Now = func() time.Time { return *now }
		c.SessionTTL = 10 * time.Hour
		c.SessionMaxAge = 30 * time.Hour
	})
	return o
}

func sessionReq(o *OIDC, s map[string]any) *http.Request {
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "__Host-clusterdeck_session", Value: o.seal(s)})
	return req
}

func TestRenewSlidesIdleExpiry(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	o := slidingOIDC(t, &now)
	req := sessionReq(o, map[string]any{"u": "casey", "e": now.Add(5 * time.Hour).Unix(), "a": now.Add(20 * time.Hour).Unix()})
	rec := httptest.NewRecorder()
	o.Renew(rec, req)
	c := cookie(t, rec, "__Host-clusterdeck_session")
	renewed := httptest.NewRequest("GET", "/", nil)
	renewed.AddCookie(c)
	if o.User(renewed) != "casey" {
		t.Fatal("renewed cookie is not a valid session")
	}
	now = now.Add(9 * time.Hour)
	if o.User(renewed) != "casey" {
		t.Fatal("idle expiry did not slide: session is gone 9h after a renewal that promised 10h")
	}
	now = now.Add(2 * time.Hour)
	if o.User(renewed) != "" {
		t.Fatal("renewed session outlived its idle timeout")
	}
}

func TestRenewSkipsFreshSession(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	o := slidingOIDC(t, &now)
	rec := httptest.NewRecorder()
	o.Renew(rec, sessionReq(o, map[string]any{"u": "casey", "e": now.Add(10 * time.Hour).Unix(), "a": now.Add(30 * time.Hour).Unix()}))
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("a session with its full idle time left was re-issued: %v", rec.Result().Cookies())
	}
}

func TestRenewNeverPassesAbsoluteLimit(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	o := slidingOIDC(t, &now)
	abs := now.Add(3 * time.Hour)
	rec := httptest.NewRecorder()
	o.Renew(rec, sessionReq(o, map[string]any{"u": "casey", "e": now.Add(time.Hour).Unix(), "a": abs.Unix()}))
	c := cookie(t, rec, "__Host-clusterdeck_session")
	if c.MaxAge != int((3 * time.Hour).Seconds()) {
		t.Fatalf("MaxAge = %d, want it capped at the 3h left until the absolute limit", c.MaxAge)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(c)
	now = abs.Add(time.Second)
	if o.User(req) != "" {
		t.Fatal("renewal pushed the session past its absolute limit")
	}
}

func TestSessionPastAbsoluteLimitIsRefused(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	o := slidingOIDC(t, &now)
	req := sessionReq(o, map[string]any{"u": "casey", "e": now.Add(5 * time.Hour).Unix(), "a": now.Add(-time.Second).Unix()})
	if o.User(req) != "" {
		t.Fatal("a session past its absolute limit was accepted although idle time remained")
	}
	rec := httptest.NewRecorder()
	o.Renew(rec, req)
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("a session past its absolute limit was renewed")
	}
}

func TestRenewIgnoresNonSessions(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	o := slidingOIDC(t, &now)
	for name, req := range map[string]*http.Request{
		"no cookie":   httptest.NewRequest("GET", "/", nil),
		"expired":     sessionReq(o, map[string]any{"u": "casey", "e": now.Unix(), "a": now.Add(time.Hour).Unix()}),
		"no user":     sessionReq(o, map[string]any{"u": "", "e": now.Add(time.Hour).Unix(), "a": now.Add(20 * time.Hour).Unix()}),
		"legacy no a": sessionReq(o, map[string]any{"u": "casey", "e": now.Add(time.Hour).Unix()}),
		"tampered": func() *http.Request {
			r := httptest.NewRequest("GET", "/", nil)
			r.AddCookie(&http.Cookie{Name: "__Host-clusterdeck_session", Value: "x.y"})
			return r
		}(),
	} {
		rec := httptest.NewRecorder()
		o.Renew(rec, req)
		if len(rec.Result().Cookies()) != 0 {
			t.Errorf("%s: Renew set a cookie", name)
		}
	}
}

func TestSignInSetsAbsoluteLimit(t *testing.T) {
	idp := newIdP(t)
	now := time.Now()
	o, mux := newOIDC(t, idp, func(c *Config) {
		c.Now = func() time.Time { return now }
		c.SessionTTL = 10 * time.Hour
		c.SessionMaxAge = 30 * time.Hour
	})
	login, state := startLogin(t, idp, mux, "/")
	rec := callback(mux, login, "code=good-code&state="+state)
	c := cookie(t, rec, "__Host-clusterdeck_session")
	if c.MaxAge != int((10 * time.Hour).Seconds()) {
		t.Fatalf("MaxAge = %d, want the 10h idle timeout", c.MaxAge)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(c)
	now = now.Add(9 * time.Hour)
	rec2 := httptest.NewRecorder()
	o.Renew(rec2, req)
	renewed := cookie(t, rec2, "__Host-clusterdeck_session")
	req2 := httptest.NewRequest("GET", "/", nil)
	req2.AddCookie(renewed)
	now = now.Add(21*time.Hour + time.Second)
	if o.User(req2) != "" {
		t.Fatal("the session outlived the 30h absolute limit set at sign-in")
	}
}

func TestDefaultSessionLimits(t *testing.T) {
	o, _ := newOIDC(t, newIdP(t), nil)
	if o.cfg.SessionTTL != 7*24*time.Hour || o.cfg.SessionMaxAge != 30*24*time.Hour {
		t.Fatalf("defaults = %v idle, %v absolute", o.cfg.SessionTTL, o.cfg.SessionMaxAge)
	}
}

func TestLogoutIsLogged(t *testing.T) {
	idp := newIdP(t)
	logs := &bytes.Buffer{}
	o, mux := newOIDC(t, idp, func(c *Config) { c.Logger = slog.New(slog.NewJSONHandler(logs, nil)) })

	req := httptest.NewRequest("GET", "/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: "__Host-clusterdeck_session", Value: o.seal(map[string]any{"u": "casey", "e": time.Now().Add(time.Hour).Unix()})})
	mux.ServeHTTP(httptest.NewRecorder(), req)
	var line map[string]any
	if err := json.Unmarshal(logs.Bytes(), &line); err != nil || line["level"] != "INFO" || line["msg"] != "signed out" || line["user"] != "casey" {
		t.Fatalf("a sign-out with a session logs: %q", logs)
	}

	for name, value := range map[string]string{
		"no session":      "",
		"expired session": o.seal(map[string]any{"u": "casey", "e": time.Now().Add(-time.Hour).Unix()}),
		"forged session":  "x.y",
	} {
		logs.Reset()
		req := httptest.NewRequest("GET", "/auth/logout", nil)
		if value != "" {
			req.AddCookie(&http.Cookie{Name: "__Host-clusterdeck_session", Value: value})
		}
		mux.ServeHTTP(httptest.NewRecorder(), req)
		if logs.Len() != 0 {
			t.Errorf("%s: a sign-out without a live session logs %q", name, logs)
		}
	}
}
