// BigPing Satellite. The local policy is the upper bound on hub requests.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

type service struct {
	ID    string `json:"id"`
	Alias string `json:"alias"`
	Kind  string `json:"kind"`
	Port  int    `json:"port"`
}

func (s service) selection() string { return fmt.Sprintf("%s:%s:%d", s.Alias, s.Kind, s.Port) }

var validID = regexp.MustCompile(`^[a-f0-9]{16}$`)
var validSelection = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?:(https|tcp|ssh):[1-9][0-9]{0,4}$`)
var invalid = errors.New("invalid or insecure local state")

func validOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && raw == "https://"+u.Host
}
func private(path string, dir bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if (dir && !info.IsDir()) || (!dir && !info.Mode().IsRegular()) || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return invalid
	}
	return nil
}
func create(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	return errors.Join(err, closeErr)
}
func identity(path string) (ed25519.PrivateKey, error) {
	err := private(path, false)
	if errors.Is(err, os.ErrNotExist) {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		return key, create(path, key.Seed())
	}
	if err != nil {
		return nil, err
	}
	seed, err := os.ReadFile(path)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, invalid
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

var client = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func post(ctx context.Context, endpoint string, body, result any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("HTTPS connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("gateway returned HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 32768)).Decode(result)
}
func pair(ctx context.Context, origin, state string, key ed25519.PrivateKey) error {
	if !validOrigin(origin) {
		return errors.New("expected -gateway https://host")
	}
	if _, err := os.Lstat(state); !errors.Is(err, os.ErrNotExist) {
		return errors.New("device already paired or inaccessible")
	}
	fmt.Fprintln(os.Stderr, "Enter pairing code on stdin:")
	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() || !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(scanner.Text()) {
		return errors.New("invalid code")
	}
	grant := scanner.Text()
	pub := key.Public().(ed25519.PublicKey)
	proof := ed25519.Sign(key, append([]byte("bigping:pair:v1\x00"+grant+"\x00"), pub...))
	var out struct{ Device string }
	err := post(ctx, origin+"/satellite/pair", map[string]string{"grant": grant, "public": hex.EncodeToString(pub), "signature": hex.EncodeToString(proof)}, &out)
	if err != nil {
		return err
	}
	if !validID.MatchString(out.Device) {
		return invalid
	}
	if err = create(state, []byte(origin+"\n"+out.Device)); err != nil {
		return err
	}
	fmt.Printf("Device %s\nSHA256 %x\n", out.Device, sha256.Sum256(pub))
	return nil
}
func syncDevice(ctx context.Context, origin, id string, key ed25519.PrivateKey, approved []string) ([]service, error) {
	now := time.Now().Unix()
	statement := fmt.Sprintf("bigping:sync:v1\x00%s\x00%d\x00%s", id, now, strings.Join(approved, ","))
	var out struct{ Services []service }
	err := post(ctx, origin+"/satellite/sync", map[string]any{"device": id, "ts": now, "approved": approved, "signature": hex.EncodeToString(ed25519.Sign(key, []byte(statement)))}, &out)
	if err != nil {
		return nil, err
	}
	if out.Services == nil || len(out.Services) > 16 {
		return nil, invalid
	}
	for _, s := range out.Services {
		if !validID.MatchString(s.ID) || !validSelection.MatchString(s.selection()) || s.Port > 65535 {
			return nil, invalid
		}
	}
	return out.Services, nil
}
func run() error {
	dir := flag.String("state", ".satellite", "private state directory")
	origin := flag.String("gateway", "", "HTTPS origin for pairing")
	allow := flag.String("allow", "", "comma-separated alias:kind:port selections on 127.0.0.1")
	lab := flag.String("lab", "", "optional private local Xray fixture configuration")
	transport := flag.String("transport", "", "private VLESS/TLS transport profile")
	flag.Parse()
	if flag.Arg(0) == "version" {
		fmt.Println("Satellite · Xray-core", engineVersion())
		return nil
	}
	if *transport != "" && *lab != "" {
		return invalid
	}
	mode := flag.Arg(0)
	if flag.NArg() != 1 || (mode != "pair" && mode != "run" && mode != "sync") {
		return errors.New("usage: satellite [flags] pair|sync|run")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if mode == "pair" {
		if err := os.MkdirAll(*dir, 0700); err != nil {
			return err
		}
	}
	if err := private(*dir, true); err != nil {
		return err
	}
	path := filepath.Join(*dir, "key")
	state := filepath.Join(*dir, "device")
	if mode != "pair" {
		if err := private(path, false); err != nil {
			return err
		}
	}
	key, err := identity(path)
	if err != nil {
		return err
	}
	if mode == "pair" {
		return pair(ctx, *origin, state, key)
	}
	if err := private(state, false); err != nil {
		return err
	}
	raw, err := os.ReadFile(state)
	if err != nil {
		return err
	}
	endpoint, id, ok := strings.Cut(string(raw), "\n")
	if !ok || !validOrigin(endpoint) || !validID.MatchString(id) {
		return invalid
	}
	policy := strings.Split(*allow, ",")
	for _, p := range policy {
		if p != "" && !validSelection.MatchString(p) {
			return errors.New("invalid -allow selection")
		}
	}
	approved := []string{}
	var tunnel bridge
	defer tunnel.stop()
	if mode == "run" && (*transport != "" || *lab != "") {
		selected := *transport
		if *lab != "" {
			selected = *lab
		}
		if err := tunnel.start(ctx, selected, id, *lab != ""); err != nil {
			return err
		}
	}
	for {
		services, err := syncDevice(ctx, endpoint, id, key, approved)
		approved = []string{}
		var allowed []service
		if err == nil {
			for _, s := range services {
				matched := slices.Contains(policy, s.selection())
				if matched {
					approved = append(approved, s.ID)
					allowed = append(allowed, s)
				}
				fmt.Printf("%s %s allowed=%t\n", s.ID, s.selection(), matched)
			}
		}
		if mode == "sync" {
			return err
		}
		tunnel.reconcile(allowed, err == nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Sync failed:", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(15 * time.Second):
		}
	}
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
