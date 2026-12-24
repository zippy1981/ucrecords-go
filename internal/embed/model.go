package embed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// ModelSource is where a model file comes from and what it must be.
type ModelSource struct {
	URL    string
	SHA256 string // lower-case hex
	Size   int64
}

// HelperModelSource is HelperModel's file as Ollama's registry serves it. The address is the file's
// digest, and it is the file that made the stored vectors. The model's own repository has an f16
// file too, but not the same bytes.
var HelperModelSource = ModelSource{
	URL: "https://registry.ollama.ai/v2/library/nomic-embed-text/blobs/" +
		"sha256:970aa74c0a90ef7482477cf803618e776e173c007bf957f635f1015bfcfef0e6",
	SHA256: "970aa74c0a90ef7482477cf803618e776e173c007bf957f635f1015bfcfef0e6",
	Size:   274290656,
}

// modelPartial matches the temporary files of FetchModel.
const modelPartial = "ucr-model-*.part"

// FetchModel downloads the model file to target. The file appears there only when it is complete and
// its checksum matches, so a file at target is always usable. When the right file is there already
// it does nothing and returns false. It does not replace a different file: that one is the user's.
func FetchModel(ctx context.Context, src ModelSource, target, userAgent string, log io.Writer) (fetched bool, err error) {
	if isFile(target) {
		sum, err := fileSHA256(target)
		if err != nil {
			return false, err
		}
		if sum != src.SHA256 {
			return false, fmt.Errorf("%s is not the model ucr expects (its sha256 is %s); remove it to download the model", target, sum)
		}
		return false, nil
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	removeStaleModels(dir)

	tmp, err := os.CreateTemp(dir, modelPartial)
	if err != nil {
		return false, err
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name()) // does nothing once the file has its name
	}()
	if err := download(ctx, src, tmp, userAgent, log); err != nil {
		return false, err
	}
	// CreateTemp makes the file private to its user; the model is not a secret.
	if err := tmp.Chmod(0o644); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		fmt.Fprintf(log, "warning: %v\n", err)
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Rename(tmp.Name(), target); err != nil {
		// Another ucr may have put the same file there and be using it, which Windows refuses to replace.
		if sum, sumErr := fileSHA256(target); sumErr == nil && sum == src.SHA256 {
			return true, nil
		}
		return false, err
	}
	return true, nil
}

// download writes the model to out and checks its size and checksum.
func download(ctx context.Context, src ModelSource, out io.Writer, userAgent string, log io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	client := &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ResponseHeaderTimeout: 60 * time.Second,
	}}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download the embedding model: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download the embedding model: %s: HTTP %d", src.URL, resp.StatusCode)
	}
	fmt.Fprintf(log, "downloading the embedding model (%d MB) from %s\n", src.Size>>20, src.URL)
	hash := sha256.New()
	// One byte past the size is enough to see that the file is too long.
	body := io.TeeReader(io.LimitReader(resp.Body, src.Size+1), &modelProgress{total: src.Size, log: log})
	n, err := io.Copy(io.MultiWriter(out, hash), body)
	if err != nil {
		return fmt.Errorf("download the embedding model: %w", err)
	}
	if sum := hex.EncodeToString(hash.Sum(nil)); n != src.Size || sum != src.SHA256 {
		return fmt.Errorf("the embedding model download is damaged: got %d bytes with sha256 %s, want %d bytes with %s",
			n, sum, src.Size, src.SHA256)
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// removeStaleModels deletes partial downloads left by a process that was killed. A file changed in
// the last hour may belong to a download that is still running, so it is left alone.
func removeStaleModels(dir string) {
	matches, _ := filepath.Glob(filepath.Join(dir, modelPartial))
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil && time.Since(fi.ModTime()) > time.Hour {
			os.Remove(m)
		}
	}
}

// modelProgress reports every 32 MB.
type modelProgress struct {
	total, written, reported int64
	log                      io.Writer
}

func (p *modelProgress) Write(b []byte) (int, error) {
	p.written += int64(len(b))
	if p.written-p.reported >= 32<<20 {
		p.reported = p.written
		fmt.Fprintf(p.log, "  %d of %d MB\n", p.written>>20, p.total>>20)
	}
	return len(b), nil
}
