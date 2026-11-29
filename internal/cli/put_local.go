package cli

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/source"
	"golang.org/x/sys/unix"
)

const maxSourceFileBytes = 1 << 20

func localFilePath(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err == nil && (u.Host != "" || u.User != nil) {
		return "", errors.New("put: file URLs must not contain a host or user information; use file:///PATH")
	}
	if err == nil && (u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#")) {
		return "", errors.New("put: file URLs must not contain a query or fragment")
	}
	if err != nil || !strings.HasPrefix(raw, "file:///") || !filepath.IsAbs(u.Path) || strings.ContainsRune(u.Path, 0) {
		return "", fmt.Errorf("put: could not parse the file URL %s; use file:///PATH", raw)
	}
	return u.Path, nil
}

func readLocalFile(path string) ([]byte, os.FileInfo, error) {
	// Lstat gives the user a specific diagnostic. O_NOFOLLOW also checks at open.
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, nil, fmt.Errorf("put: file: does not accept symbolic links: %s", path)
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("put: file: must point to one regular file: %s", path)
	}
	return readRegularAt(unix.AT_FDCWD, path, maxSourceFileBytes)
}

func (a *App) putLocalFile(raw string) error {
	path, err := localFilePath(raw)
	if err != nil {
		return err
	}
	original, info, err := readLocalFile(path)
	if err != nil {
		return err
	}
	name := filepath.Base(path)
	submitted, err := source.LocalFileContent(name, string(original), info.ModTime())
	switch {
	case errors.Is(err, source.ErrHTTPSLocalFile):
		return fmt.Errorf("put: the source_url in %s is an HTTPS URL. Use a regular path without file: kioku put %s", name, shellQuote(path))
	case errors.Is(err, source.ErrLocalFileSource):
		return fmt.Errorf("put: omit source_url in %s or use kioku:local", name)
	case err != nil:
		return fmt.Errorf("%s: %w", path, err)
	case len(submitted) > maxSourceFileBytes:
		return fmt.Errorf("%s exceeds 1 MiB", path)
	}
	endpoint, err := a.projectPath()
	if err != nil {
		return err
	}
	if err := a.selectCredential(false); err != nil {
		return err
	}
	var result model.PutResponse
	code, err := a.postPut(endpoint, model.PutRequest{File: &model.FileInput{Name: name, Content: submitted}}, &result)
	if code >= 400 && err != nil {
		return fmt.Errorf("server error: %w", err)
	}
	if err != nil || !source.IsLocalKey(result.SourceURL) {
		return errors.New("put: could not confirm acceptance; retry the same command without changing the content")
	}
	_, err = fmt.Fprintf(a.Out, "accepted %s\n", result.SourceURL)
	return err
}
