package update

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/updater"
)

const repo = "owner/repo"

// release is what the fake GitHub serves. Tests change one thing about a valid release.
type release struct {
	tag, asset string
	files      map[string][]byte
}

func TestCheck(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	_, otherKey, _ := ed25519.GenerateKey(nil)
	archive := []byte("archive")
	digest := sha256.Sum256(archive)
	const asset = "foxterm-v1.1.0-linux-amd64.tar.gz"
	sign := func(r *release, key ed25519.PrivateKey, sums string) {
		r.files["SHA256SUMS"] = []byte(sums)
		r.files["SHA256SUMS.sig"] = ed25519.Sign(key, []byte(sums))
	}
	sums := func(name string) string { return fmt.Sprintf("%x  %s\n", digest, name) }

	for _, tt := range []struct {
		name    string
		current string
		change  func(*release)
		found   bool
		err     string
	}{
		{name: "valid", found: true},
		{name: "from prerelease", current: "1.1.0-rc.1", found: true},
		{name: "same version", current: "1.1.0"},
		{name: "older release", current: "1.2.0"},
		{name: "no release", change: func(r *release) { r.tag = "" }},
		{name: "wrong key", change: func(r *release) { sign(r, otherKey, sums(asset)) }, err: "signature"},
		{name: "changed checksums", change: func(r *release) { r.files["SHA256SUMS"][0] ^= 1 }, err: "signature"},
		{name: "empty signature", change: func(r *release) { r.files["SHA256SUMS.sig"] = nil }, err: "signature"},
		{name: "no signature", change: func(r *release) { delete(r.files, "SHA256SUMS.sig") }, err: "404"},
		{name: "no checksums", change: func(r *release) { delete(r.files, "SHA256SUMS") }, err: "404"},
		{name: "archive not listed", change: func(r *release) { sign(r, key, sums("other.tar.gz")) }, err: "not in SHA256SUMS"},
		{name: "short checksum", change: func(r *release) { sign(r, key, "abcd  "+asset+"\n") }, err: "checksum"},
		{name: "old archive as new release", change: func(r *release) {
			r.asset = "foxterm-v1.0.0-linux-amd64.tar.gz"
			sign(r, key, sums(r.asset))
		}, err: "instead of"},
		{name: "other architecture", change: func(r *release) { r.asset = strings.Replace(asset, "amd64", "arm64", 1) }, err: "no asset"},
		{name: "too large", change: func(r *release) { sign(r, key, strings.Repeat("x", maxSumsSize+1)) }, err: "too large"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := &release{tag: "v1.1.0", asset: asset, files: map[string][]byte{}}
			sign(r, key, sums(asset))
			if tt.change != nil {
				tt.change(r)
			}
			r.files[r.asset] = archive
			p := provider(t, pub, r)
			if tt.current == "" {
				tt.current = "1.0.0"
			}
			got, err := p.Check(t.Context(), updater.CheckRequest{CurrentVersion: tt.current, Platform: "linux", Arch: "amd64"})
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) || got != nil {
					t.Fatalf("got %v, %v; want error %q", got, err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !tt.found {
				if got != nil {
					t.Fatalf("unexpected release %v", got)
				}
				return
			}
			if got == nil || got.Version != "1.1.0" || !bytes.Equal(got.Verification.Digest, digest[:]) {
				t.Fatalf("wrong release: %+v", got)
			}
			if url := p.NotesURL(got); !strings.HasSuffix(url, "/owner/repo/releases/tag/v1.1.0") {
				t.Errorf("wrong notes URL %s", url)
			}
			var out bytes.Buffer
			if err := p.Download(t.Context(), got, &out, func(_, _ int64) {}); err != nil || !bytes.Equal(out.Bytes(), archive) {
				t.Errorf("download: %q, %v", out.Bytes(), err)
			}
		})
	}
}

// Every system must find its own archive in a release that has all of them.
func TestCheckFindsPlatform(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &release{tag: "v1.1.0", files: map[string][]byte{"foxterm-v1.1.0.svg": nil, "SHA256SUMS.sshsig": nil}}
	var sums strings.Builder
	systems := []string{"darwin", "linux", "windows"}
	for _, platform := range systems {
		for _, arch := range []string{"amd64", "arm64"} {
			name := fmt.Sprintf("foxterm-v1.1.0-%s-%s.tar.gz", platform, arch)
			r.files[name] = []byte(platform + arch)
			fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(r.files[name]), name)
		}
	}
	r.files["SHA256SUMS"] = []byte(sums.String())
	r.files["SHA256SUMS.sig"] = ed25519.Sign(key, r.files["SHA256SUMS"])
	p := provider(t, pub, r)
	for _, platform := range systems {
		for _, arch := range []string{"amd64", "arm64"} {
			got, err := p.Check(t.Context(), updater.CheckRequest{CurrentVersion: "1.0.0", Platform: platform, Arch: arch})
			if err != nil {
				t.Errorf("%s %s: %v", platform, arch, err)
				continue
			}
			if want := sha256.Sum256([]byte(platform + arch)); !bytes.Equal(got.Verification.Digest, want[:]) {
				t.Errorf("%s %s: got %s", platform, arch, got.Artifact.Filename)
			}
		}
	}
}

func provider(t *testing.T, pub ed25519.PublicKey, r *release) *Provider {
	t.Helper()
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	download := "/" + repo + "/releases/download/" + r.tag + "/"
	mux.HandleFunc("/repos/"+repo+"/releases/latest", func(w http.ResponseWriter, q *http.Request) {
		if r.tag == "" {
			http.NotFound(w, q)
			return
		}
		assets := []map[string]any{}
		for _, name := range slices.Sorted(maps.Keys(r.files)) {
			assets = append(assets, map[string]any{"name": name, "url": server.URL + download + name})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": r.tag,
			"assets":   assets,
		})
	})
	mux.HandleFunc(download, func(w http.ResponseWriter, q *http.Request) {
		data, ok := r.files[strings.TrimPrefix(q.URL.Path, download)]
		if !ok {
			http.NotFound(w, q)
			return
		}
		_, _ = w.Write(data)
	})
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(Config{
		Repository: repo,
		PublicKey:  pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}),
		API:        server.URL,
		Site:       server.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNewRejectsBadKey(t *testing.T) {
	if _, err := New(Config{Repository: repo, PublicKey: []byte("x")}); err == nil {
		t.Error("no error for a bad key")
	}
}
