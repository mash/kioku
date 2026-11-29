package cli

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"sync"
	"time"
)

func (a *App) login(args []string) error {
	f := a.flags("login", a.Err)
	provider := f.String("provider", "google", a.text("flag.login_provider", nil))
	if err := parseFlags(f, args); err != nil {
		return err
	}
	return a.loopback(*provider)
}

func (a *App) loopback(provider string) error {
	startPath, finishPath := "/api/auth/loopback", "/api/auth/loopback/token"
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Minute)
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	verifier, state := newToken(), newToken()
	// Keep the attempt's deadline and credential writes local to this flow.
	attempt := *a
	attempt.ctx = ctx
	var device struct{ Device, URL string }
	if _, err := attempt.request("POST", startPath, map[string]string{
		"provider": provider, "code_challenge": challenge(verifier), "code_challenge_method": "S256",
		"redirect_uri": "http://" + listener.Addr().String() + "/callback", "state": state,
	}, &device); err != nil {
		return err
	}
	origin, err := browserOrigin(a.Config.Server, device.URL)
	if err != nil {
		return err
	}
	if device.Device == "" {
		return messageError("login.empty_request", nil)
	}
	result := make(chan error, 1)
	var accountMessage string
	var mu sync.Mutex
	handled := false
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			a.loginPage(w, http.StatusMethodNotAllowed, a.text("login.unverified", nil), a.text("login.return_to_browser", nil))
			return
		}
		q := r.URL.Query()
		if q.Get("state") != state {
			a.loginPage(w, http.StatusBadRequest, a.text("login.unverified", nil), a.text("login.state_mismatch", nil))
			return
		}
		mu.Lock()
		alreadyHandled := handled
		handled = true
		mu.Unlock()
		if alreadyHandled {
			a.loginPage(w, http.StatusOK, a.text("login.finished", nil), a.text("login.check_result", nil))
			return
		}
		var err error
		var response struct {
			Token, Provider, Name, Email string
		}
		switch {
		case q.Has("error"):
			if q.Get("error") == "access_denied" {
				err = messageError("login.cancelled", nil)
			} else {
				err = messageError("login.server_failed", nil)
			}
		case q.Get("code") == "":
			err = messageError("login.missing_code", nil)
		default:
			_, err = attempt.request("POST", finishPath, map[string]string{"device": device.Device, "code": q.Get("code"), "code_verifier": verifier}, &response)
			if err == nil && response.Token == "" {
				err = messageError("login.empty_token", nil)
			}
			if err == nil {
				err = ctx.Err()
			}
			if err == nil {
				attempt.Config.Token = response.Token
				err = attempt.saveCredentials()
			}
		}
		if err != nil {
			a.loginPage(w, http.StatusBadRequest, a.text("login.failed", nil), a.errorText(err)+"\n"+a.text("login.retry", nil))
		} else {
			accountMessage = a.text("login.success", messageArgs{"Email": response.Email, "Provider": response.Provider})
			a.loginPage(w, http.StatusOK, accountMessage, response.Name+"\n"+a.text("login.close_tab", nil))
		}
		result <- err
	})}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	defer func() {
		cancel()
		// Let the callback finish writing its page before closing the listener.
		shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
		}
	}()
	_, _ = fmt.Fprintln(a.Out, a.text("login.target", messageArgs{"Origin": origin, "URL": device.URL}))
	if err := openBrowser(a.Config.Server, device.URL); err != nil {
		_, _ = fmt.Fprintln(a.Err, a.text("login.browser_failed", messageArgs{"Detail": a.errorText(err)}))
	}
	select {
	case err := <-result:
		if err != nil {
			return err
		}
		a.Config.Token = attempt.Config.Token
		_, _ = fmt.Fprintln(a.Out, accountMessage)
		return nil
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return messageError("login.timeout", nil)
		}
		return ctx.Err()
	case err := <-serveErr:
		return err
	}
}

//go:embed templates/login.html
var loginPageFiles embed.FS

var loginPageTemplate = template.Must(template.ParseFS(loginPageFiles, "templates/login.html"))

func (a *App) loginPage(w http.ResponseWriter, status int, title, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_ = loginPageTemplate.Execute(w, struct{ Language, Title, Message string }{a.uiLanguage(), title, message})
}
