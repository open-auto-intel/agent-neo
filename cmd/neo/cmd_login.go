package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/security"
)

func cmdLogin(configPath string) {
	cfg := loadConfig(configPath)

	auth := security.NewAuth(security.AuthConfig{
		Enabled:       true,
		Issuer:        cfg.GitLab.URL, // TODO: read from enterprise.auth config
		ClientID:      os.Getenv("NEO_OAUTH_CLIENT_ID"),
		ClientSecret:  os.Getenv("NEO_OAUTH_CLIENT_SECRET"),
		RedirectURL:   "http://localhost:8085/auth/callback",
	})

	if !auth.IsEnabled() {
		fmt.Println("Auth not configured. Set enterprise.auth in neo.yaml")
		return
	}

	// Start temporary local server for OAuth callback
	codeCh := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/callback", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		if code == "" {
			fmt.Fprintf(w, "Error: no code in callback")
			return
		}
		codeCh <- code
		fmt.Fprintf(w, "<h1>Authenticated</h1><p>You can close this window.</p>")
	})

	srv := &http.Server{Addr: ":8085", Handler: mux}
	go srv.ListenAndServe()
	defer srv.Shutdown(context.Background())

	// Open browser
	url := auth.LoginURL()
	fmt.Printf("[neo] opening browser for login...\n")
	openBrowser(url)
	fmt.Printf("[neo] waiting for OAuth callback...\n")

	// Wait for callback
	select {
	case code := <-codeCh:
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		token, err := auth.ExchangeCode(ctx, code)
		if err != nil {
			log.Fatalf("login failed: %v", err)
		}

		if err := security.SaveToken(token); err != nil {
			log.Fatalf("save token: %v", err)
		}

		fmt.Printf("[neo] logged in as %s\n", token.Email)

	case <-time.After(2 * time.Minute):
		fmt.Println("Login timed out. Try again.")
	}
}

func cmdLogout(configPath string) {
	if err := security.DeleteToken(); err != nil {
		fmt.Println("Not logged in.")
		return
	}
	fmt.Println("[neo] logged out")
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	}
	if cmd != nil {
		cmd.Start()
	}
}
