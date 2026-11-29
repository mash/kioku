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
		return "", messageError("put.file_host", nil)
	}
	if err == nil && (u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#")) {
		return "", messageError("put.file_query", nil)
	}
	if err != nil || !strings.HasPrefix(raw, "file:///") || !filepath.IsAbs(u.Path) || strings.ContainsRune(u.Path, 0) {
		return "", messageError("put.invalid_file_url", messageArgs{"Path": raw})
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
		return nil, nil, messageError("put.file_symlink", messageArgs{"Path": path})
	}
	if !info.Mode().IsRegular() {
		return nil, nil, messageError("put.file_regular", messageArgs{"Path": path})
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
		return messageError("put.use_path", messageArgs{"Name": name, "Path": shellQuote(path)})
	case errors.Is(err, source.ErrLocalFileSource):
		return messageError("put.invalid_local_source", messageArgs{"Name": name})
	case err != nil:
		return fmt.Errorf("%s: %w", path, err)
	case len(submitted) > maxSourceFileBytes:
		return messageError("put.size_limit", messageArgs{"Path": path})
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
		return &cliMessageError{key: "put.server_error", cause: err}
	}
	if err != nil || !source.IsLocalKey(result.SourceURL) {
		return messageError("put.unconfirmed_local", nil)
	}
	_, err = fmt.Fprintf(a.Out, "accepted %s\n", result.SourceURL)
	return err
}
