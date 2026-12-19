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
	f := newFlagSet("login", a.Err)
	provider := f.String("provider", "google", "google or github")
	if err := f.Parse(args); err != nil {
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
		return errors.New("server returned an empty login request; run kioku login again")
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
			loginPage(w, http.StatusMethodNotAllowed, "Could not verify login", "Return to the browser where you started authentication.")
			return
		}
		q := r.URL.Query()
		if q.Get("state") != state {
			loginPage(w, http.StatusBadRequest, "Could not verify login", "This does not match the current login request. Return to the browser where you started authentication.")
			return
		}
		mu.Lock()
		alreadyHandled := handled
		handled = true
		mu.Unlock()
		if alreadyHandled {
			loginPage(w, http.StatusOK, "This login attempt is already finished", "Return to the CLI to check the result.")
			return
		}
		var err error
		var response struct {
			Token, Provider, Name, Email string
		}
		switch {
		case q.Has("error"):
			if q.Get("error") == "access_denied" {
				err = errors.New("login was cancelled in the browser")
			} else {
				err = errors.New("login failed on the server; run kioku login again")
			}
		case q.Get("code") == "":
			err = errors.New("login callback did not include a code")
		default:
			_, err = attempt.request("POST", finishPath, map[string]string{"device": device.Device, "code": q.Get("code"), "code_verifier": verifier}, &response)
			if err == nil && response.Token == "" {
				err = errors.New("server returned an empty login token")
			}
			if err == nil {
				err = ctx.Err()
			}
			if err == nil {
				attempt.Config.Token, attempt.kind = response.Token, credentialHuman
				var login humanLogin
				login, _, err = attempt.identify()
				if err == nil {
					attempt.accountID = login.ID
					err = attempt.storeLogin(login)
				}
			}
		}
		if err != nil {
			loginPage(w, http.StatusBadRequest, "Login failed", err.Error()+"\nRun kioku login again.")
		} else {
			accountMessage = fmt.Sprintf("Logged in: %s (%s)", response.Email, response.Provider)
			loginPage(w, http.StatusOK, accountMessage, response.Name+"\nClose this tab and return to the CLI.")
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
	_, _ = fmt.Fprintf(a.Out, "Login server: %s\nAuthenticate in a browser on this device:\n%s\nPress Ctrl-C to cancel\n", origin, device.URL)
	if err := openBrowser(a.Config.Server, device.URL); err != nil {
		_, _ = fmt.Fprintf(a.Err, "Could not open the browser. Paste the displayed URL into a browser on this device: %s\n", err)
	}
	select {
	case err := <-result:
		if err != nil {
			return err
		}
		a.Config.Token, a.accountID, a.kind = attempt.Config.Token, attempt.accountID, credentialHuman
		_, _ = fmt.Fprintln(a.Out, accountMessage)
		return nil
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return errors.New("login timed out; run kioku login again")
		}
		return ctx.Err()
	case err := <-serveErr:
		return err
	}
}

//go:embed templates/login.html
var loginPageFiles embed.FS

var loginPageTemplate = template.Must(template.ParseFS(loginPageFiles, "templates/login.html"))

func loginPage(w http.ResponseWriter, status int, title, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_ = loginPageTemplate.Execute(w, struct{ Title, Message string }{title, message})
}
