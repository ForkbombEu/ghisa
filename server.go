package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// setCORSHeaders sets the only CORS headers ghisa emits. The allow list covers
// the DPoP and wallet-attestation headers OpenID4VC browser wallets send; the
// expose list covers the response headers they must be able to read.
func setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Accept, Accept-Language, Authorization, Content-Type, DPoP, OAuth-Client-Attestation, OAuth-Client-Attestation-PoP")
	w.Header().Set("Access-Control-Expose-Headers", "DPoP-Nonce, WWW-Authenticate, OAuth-Client-Attestation-Challenge, Retry-After, Location")
	w.Header().Set("Access-Control-Max-Age", "600")
}

func proxyHandler(w http.ResponseWriter, r *http.Request) {
	setCORSHeaders(w)

	if r.Method == "OPTIONS" {
		return
	}

	targetURL := r.URL.Query().Get("url")
	if targetURL == "" {
		http.Error(w, "Missing url parameter", http.StatusBadRequest)
		return
	}

	proxyURL, err := url.Parse(targetURL)
	if err != nil {
		http.Error(w, "Invalid url parameter", http.StatusBadRequest)
		return
	}

	var req *http.Request
	if r.Method == http.MethodPost {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "GHISA: Failed to read request body", http.StatusInternalServerError)
			return
		}
		req, err = http.NewRequest(http.MethodPost, proxyURL.String(), strings.NewReader(string(body)))
		if err != nil {
			http.Error(w, "GHISA: Failed to create request", http.StatusInternalServerError)
			return
		}
		req.Header = r.Header
	} else {
		req, err = http.NewRequest(http.MethodGet, proxyURL.String(), nil)
		if err != nil {
			http.Error(w, "GHISA: Failed to create request", http.StatusInternalServerError)
			return
		}
		req.Header = r.Header
	}

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "GHISA: Failed to make request", http.StatusInternalServerError)
		return
	}
	defer resp.Body.Close()

	for key, values := range resp.Header {
		// Upstream CORS headers would duplicate ghisa's own, which browsers reject.
		if strings.HasPrefix(strings.ToLower(key), "access-control-") {
			continue
		}
		for _, value := range values {
			if strings.EqualFold(key, "Set-Cookie") {
				value = stripCookieDomain(value)
			}
			w.Header().Add(key, value)
		}
	}

	w.WriteHeader(resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		http.Error(w, "GHISA: Failed to read response body", http.StatusInternalServerError)
		return
	}
	w.Write(body)
}

// stripCookieDomain removes the Domain attribute from a Set-Cookie value.
// Upstream issuers scope their session cookies to their own host (e.g.
// Domain=.pre.issuer.wallet.ipzs.it). A client that receives such a header
// from the proxy host rejects it per RFC 6265, so the cookie is never stored
// and never replayed on subsequent requests. Dropping Domain makes the cookie
// host-only for the proxy, keeping the session alive through the proxy.
func stripCookieDomain(setCookie string) string {
	attributes := strings.Split(setCookie, ";")
	kept := make([]string, 0, len(attributes))
	for _, attribute := range attributes {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(attribute)), "domain=") {
			continue
		}
		kept = append(kept, attribute)
	}
	return strings.Join(kept, ";")
}

func healthHandler(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if req.URL.Path != "/health" {
		http.NotFound(w, req)
		return
	}

	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "Server is healthy")
}

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/", proxyHandler)
	mux.HandleFunc("/health", healthHandler)

	port := os.Getenv("PORT")
	if port == "" {
		port = "5552"
	}

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-quit
		log.Println("GHISA: Shutting down server...")

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := server.Shutdown(ctx); err != nil {
			log.Fatalf("GHISA: Could not gracefully shut down server: %v\n", err)
		}
		log.Println("GHISA server stopped")
	}()

	log.Printf("GHISA: proxy server is running on port %s...", port)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("GHISA: Could not listen on port %s: %v\n", port, err)
	}
}
