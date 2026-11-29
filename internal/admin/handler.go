package admin

import (
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

type AuthMode string

const (
	AuthNone  AuthMode = "none"
	AuthToken AuthMode = "token"
	AuthIP    AuthMode = "ip"
)

func (mode AuthMode) Valid() bool {
	return mode == AuthNone || mode == AuthToken || mode == AuthIP
}

// Access is the viewer authentication for the admin listener.
type Access struct {
	Auth       AuthMode
	TokenHash  [sha256.Size]byte
	AllowedIPs []netip.Prefix
}

func (access Access) validate() error {
	switch access.Auth {
	case AuthNone:
		if len(access.AllowedIPs) != 0 || access.TokenHash != [sha256.Size]byte{} {
			return fmt.Errorf("auth none takes no credentials or allowed IPs")
		}
	case AuthToken:
		if access.TokenHash == [sha256.Size]byte{} || len(access.AllowedIPs) != 0 {
			return fmt.Errorf("auth token requires only a token hash")
		}
	case AuthIP:
		if len(access.AllowedIPs) == 0 || access.TokenHash != [sha256.Size]byte{} {
			return fmt.Errorf("auth ip requires only allowed IPs")
		}
	default:
		return fmt.Errorf("auth must be none, token, or ip")
	}
	return nil
}

const (
	UIPath     = "/ui/"
	APIPath    = "/ui/api/domains"
	cacheTTL   = 5 * time.Second
	csp        = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	authRealm  = `Basic realm="CertPouch", charset="UTF-8"`
	staticRoot = "static"
)

//go:embed static
var static embed.FS

var page = template.Must(template.New("index.html").Funcs(template.FuncMap{
	"time": func(value *time.Time) string {
		if value == nil {
			return "—"
		}
		return value.UTC().Format("2006-01-02 15:04 UTC")
	},
	"join":  strings.Join,
	"label": label,
}).ParseFS(static, staticRoot+"/index.html"))

type Handler struct {
	access Access
	source Source
	logger *slog.Logger
	now    func() time.Time
	mux    *http.ServeMux

	mu     sync.Mutex
	cached Report
	until  time.Time
}

func NewHandler(access Access, source Source, logger *slog.Logger) (*Handler, error) {
	return newHandler(access, source, logger, time.Now)
}

func newHandler(access Access, source Source, logger *slog.Logger, now func() time.Time) (*Handler, error) {
	if err := access.validate(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	h := &Handler{access: access, source: source, logger: logger, now: now, mux: http.NewServeMux()}
	h.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, UIPath, http.StatusFound)
	})
	h.mux.HandleFunc("GET "+UIPath+"{$}", h.page)
	h.mux.HandleFunc("GET "+APIPath, h.api)
	for _, name := range []string{"app.css", "app.js"} {
		h.mux.HandleFunc("GET "+UIPath+name, h.asset(name))
	}
	return h, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Cache-Control", "no-store")
	header.Set("Content-Security-Policy", csp)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Frame-Options", "DENY")
	if r.TLS == nil {
		http.Error(w, "HTTPS is required", http.StatusBadRequest)
		return
	}
	if r.Method != http.MethodGet {
		header.Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.authorized(r) {
		h.logger.Warn("admin view access denied", "auth", string(h.access.Auth))
		if h.access.Auth == AuthToken {
			header.Set("WWW-Authenticate", authRealm)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) authorized(r *http.Request) bool {
	switch h.access.Auth {
	case AuthNone:
		return true
	case AuthIP:
		addrPort, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil {
			return false
		}
		addr := addrPort.Addr().Unmap()
		for _, prefix := range h.access.AllowedIPs {
			if prefix.Contains(addr) {
				return true
			}
		}
		return false
	case AuthToken:
		// Browsers send the token as the Basic password; scripts may use Bearer.
		var token string
		if _, password, ok := r.BasicAuth(); ok {
			token = password
		} else if value, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			token = value
		}
		if token == "" {
			return false
		}
		digest := sha256.Sum256([]byte(token))
		return subtle.ConstantTimeCompare(digest[:], h.access.TokenHash[:]) == 1
	}
	return false
}

// report caches one snapshot briefly so repeated reloads do not reread every
// certificate. Callers get a value copy.
func (h *Handler) report() Report {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if now.Before(h.until) {
		return h.cached
	}
	h.cached = BuildReport(h.source, now)
	h.until = now.Add(cacheTTL)
	return h.cached
}

func (h *Handler) api(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(h.report()); err != nil {
		h.logger.Error("write admin domain list", "error", err)
	}
}

func (h *Handler) page(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := page.Execute(w, h.report()); err != nil {
		h.logger.Error("render admin domain list", "error", err)
	}
}

func (h *Handler) asset(name string) http.HandlerFunc {
	contentType := "text/css; charset=utf-8"
	if strings.HasSuffix(name, ".js") {
		contentType = "text/javascript; charset=utf-8"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := static.ReadFile(staticRoot + "/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(body)
	}
}

var labels = map[string]string{
	"ok": "正常", "stale": "期限切れの取得", "unavailable": "読み取り不可", "not_configured": "未設定",
	"host": "ホスト", "alias": "別名", "target": "個別設定",
	"applied": "反映済み", "pending": "未反映", "unknown": "不明", "not_applicable": "対象外",
	"valid": "有効", "expiring": "期限間近", "expired": "期限切れ", "not_yet_valid": "有効期間前",
	"invalid": "不正", "missing": "未発行", "unreadable": "読み取り不可",
}

func label(state string) string {
	if text, ok := labels[state]; ok {
		return text
	}
	return state
}
