package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"cloud.google.com/go/firestore"
)

var (
	fs           *firestore.Client
	projectID    string
	cache        = make(map[string]cacheEntry)
	cacheMu      sync.RWMutex
	cacheTTL     = 30 * time.Second // reduce Firestore reads; adjust as you like
)

type cacheEntry struct {
	val string
	exp time.Time
}

func main() {
	ctx := context.Background()
	projectID = os.Getenv("GOOGLE_CLOUD_PROJECT")
	if projectID == "" {
		log.Fatal("GOOGLE_CLOUD_PROJECT not set")
	}
	client, err := firestore.NewClient(ctx, projectID)
	if err != nil {
		log.Fatalf("firestore.NewClient: %v", err)
	}
	fs = client

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("/", redirectHandler)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("listening on :%s", port)
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatal(err)
	}
}

func redirectHandler(w http.ResponseWriter, r *http.Request) {
	// Expect /r/{key}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 2 || parts[0] != "r" {
		http.Error(w, "Use /r/{key}", http.StatusNotFound)
		return
	}
	key := parts[1]

	// Check cache first
	if dest, ok := cacheGet(key); ok {
		send302(w, dest)
		return
	}

	// Fetch from Firestore: links/{key}
	doc, err := fs.Collection("links").Doc(key).Get(r.Context())
	if err != nil || !doc.Exists() {
		http.NotFound(w, r)
		return
	}
	dv, err := doc.DataAt("dest")
	if err != nil {
		http.Error(w, "Bad record", http.StatusInternalServerError)
		return
	}
	dest, _ := dv.(string)
	if dest == "" {
		http.Error(w, "Bad record", http.StatusInternalServerError)
		return
	}

	cacheSet(key, dest)
	send302(w, dest)
}

func send302(w http.ResponseWriter, dest string) {
	w.Header().Set("Location", dest)
	w.WriteHeader(http.StatusFound) // 302; use 307 if you care about method preservation
}

func cacheGet(k string) (string, bool) {
	cacheMu.RLock()
	ce, ok := cache[k]
	cacheMu.RUnlock()
	if !ok || time.Now().After(ce.exp) {
		return "", false
	}
	return ce.val, true
}

func cacheSet(k, v string) {
	cacheMu.Lock()
	cache[k] = cacheEntry{val: v, exp: time.Now().Add(cacheTTL)}
	cacheMu.Unlock()
}
