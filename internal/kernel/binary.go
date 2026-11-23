package kernel

import (
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/netproxy"
	"github.com/yetone/magpie/internal/steady"
)

// Version is the mihomo release magpie fetches, and Build is the one file
// of it made for this computer: mihomo publishes no checksum beside a
// release, so each file's SHA-256 is kept here, taken from the bytes
// GitHub served once and checked by hand. A version magpie doesn't know is
// refused rather than fetched unverified: an unsigned binary that runs on
// the user's machine is the one download that must be proven.
const (
	Version = "v1.19.34"
	// releaseBase is where the release's files are.
	releaseBase = "https://github.com/MetaCubeX/mihomo/releases/download/" + Version + "/"
)

// build is a file of the release: its name and the SHA-256 of the bytes
// GitHub serves, the archive as it comes, not what it holds.
type build struct {
	file   string
	sha256 string
	// zip is the archive's kind: Windows and macOS are zipped, Linux is a
	// single gzipped binary.
	zip bool
}

// builds are the files magpie knows, by os/arch. Only the two architectures
// magpie itself is built for are listed, and the amd64 ones are the
// "compatible" build, which runs on processors without the newer
// instruction sets some servers' amd64 builds require.
var builds = map[string]build{
	"windows/amd64": {"mihomo-windows-amd64-compatible-" + Version + ".zip", "cd6738d4648cc1a5f48049a1343b697ab510889d648f045c5c780fc1ab443a79", true},
	"windows/arm64": {"mihomo-windows-arm64-" + Version + ".zip", "076cb04a21377675bcf009b8d1dd83006ce2464aa537e37bce1faf6d3504f554", true},
	"linux/amd64":   {"mihomo-linux-amd64-compatible-" + Version + ".gz", "2763f5b414527f7baf6dc57e3f82f3ab561eedf34bfd7c2f2cde1f7e592efe06", false},
	"linux/arm64":   {"mihomo-linux-arm64-" + Version + ".gz", "daaf78a6240a282cdfd75bcbf98fe321f6bd52765cc29e79f344191198f0b50f", false},
}

// ErrUnsupported is a computer no mihomo build is known for.
var ErrUnsupported = errors.New("no proxy kernel is known for this computer")

// BinaryPath is where a downloaded kernel is kept, by version: one per
// release, so a new version never writes over the one a running kernel is
// executing from (which Windows refuses outright).
func BinaryPath() string {
	name := "mihomo"
	if runtime.GOOS == "windows" {
		name = "mihomo.exe"
	}
	return filepath.Join(appdir.Cache(), "kernel", Version, name)
}

// Available says whether a kernel is on disk for this computer already.
func Available() bool {
	st, err := os.Stat(BinaryPath())
	return err == nil && !st.IsDir() && st.Size() > 0
}

// Ensure has a kernel on disk for this computer, fetching it when it
// isn't there, and answers its path. b is the build for this computer, or
// ErrUnsupported. The download is checksummed before it is unpacked, so a
// file that doesn't match never becomes an executable.
func Ensure(ctx context.Context) (string, error) {
	path := BinaryPath()
	if Available() {
		return path, nil
	}
	b, ok := BuildFor(runtime.GOOS, runtime.GOARCH)
	if !ok {
		return "", fmt.Errorf("%w: %s/%s", ErrUnsupported, runtime.GOOS, runtime.GOARCH)
	}
	if b.unknown() {
		return "", fmt.Errorf("%w: %s/%s, which magpie pins no checksum for", ErrUnsupported, runtime.GOOS, runtime.GOARCH)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	archive := path + ".download"
	defer os.Remove(archive)
	if err := fetch(ctx, releaseBase+b.file, archive, b.sha256); err != nil {
		return "", err
	}
	// unpacked beside the file it becomes, then moved: a kernel never seen
	// half-written
	tmp := path + ".tmp"
	defer os.Remove(tmp)
	if err := unpack(archive, b.zip, tmp); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o755); err != nil && runtime.GOOS != "windows" {
		return "", err
	}
	if err := steady.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

// BuildFor is the release file made for goos/goarch, and whether magpie
// knows one.
func BuildFor(goos, goarch string) (build, bool) {
	b, ok := builds[goos+"/"+goarch]
	return b, ok
}

// unknown is a build table entry whose checksum isn't filled in yet.
func (b build) unknown() bool { return strings.Trim(b.sha256, "0") == "" }

// fetch downloads url to path and checks the bytes are what sha256 says.
func fetch(ctx context.Context, url, path, want string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: netproxy.Dispatch(http.DefaultTransport.(*http.Transport).Clone()), Timeout: 5 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", url, resp.Status)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), resp.Body); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, want) {
		return fmt.Errorf("the download's SHA-256 is %s, not the %s magpie pins for %s: it was not used", got, want, Version)
	}
	return nil
}

// unpack writes the kernel binary in archive to path: a zip's one
// executable, or a gzipped binary as it is.
func unpack(archive string, zipped bool, path string) error {
	if !zipped {
		f, err := os.Open(archive)
		if err != nil {
			return err
		}
		defer f.Close()
		zr, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer zr.Close()
		return writeBinary(path, zr)
	}
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()
	// the archive holds the binary and maybe a licence: the binary is the
	// one .exe, or the one file not named like a text file
	var pick *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		switch strings.ToLower(filepath.Ext(f.Name)) {
		case ".txt", ".md", ".json", ".yaml", ".yml", ".sha256":
			continue
		}
		if pick != nil {
			return errors.New("the archive holds more than one program")
		}
		pick = f
	}
	if pick == nil {
		return errors.New("the archive holds no program")
	}
	rc, err := pick.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	return writeBinary(path, rc)
}

// writeBinary writes r to path, a kernel much larger than memory wants to
// hold.
func writeBinary(path string, r io.Reader) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
