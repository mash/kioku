package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/mash/kioku/internal/atomicfile"
	"golang.org/x/sys/unix"
)

const defaultServer = "https://kioku.magicians.ee"

type Config struct {
	Server    string `json:"server"`
	Namespace string `json:"namespace"`
	Token     string `json:"-"`
}

func normalizeOrigin(value string) (string, error) {
	u, err := url.Parse(strings.TrimRight(value, "/"))
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", errors.New("server must be an HTTP(S) origin")
	}
	u.Host = strings.ToLower(u.Host)
	if u.Scheme == "https" && u.Port() == "443" || u.Scheme == "http" && u.Port() == "80" {
		u.Host = u.Hostname()
		if strings.Contains(u.Host, ":") {
			u.Host = "[" + u.Host + "]"
		}
	}
	host := u.Hostname()
	local := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" && (u.Scheme != "http" || !local) {
		return "", errors.New("HTTPS is required for remote servers")
	}
	return u.String(), nil
}

func decodeJSON(data []byte, value any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("expected one JSON object")
	}
	return nil
}

func readRegular(path string) ([]byte, error) {
	b, _, err := readRegularAt(unix.AT_FDCWD, path, -1)
	return b, err
}

// readRegularAt reads a regular file without following a link at path.
// Use a negative limit for files that have no size limit.
func readRegularAt(dirFD int, path string, limit int64) ([]byte, os.FileInfo, error) {
	fd, err := unix.Openat(dirFD, path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, messageError("error.regular_file_expected", messageArgs{"Path": path})
	}
	var r io.Reader = f
	if limit >= 0 {
		r = io.LimitReader(f, limit+1)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, nil, err
	}
	if limit >= 0 && int64(len(data)) > limit {
		return nil, nil, fmt.Errorf("%s exceeds %d MiB", path, limit>>20)
	}
	return data, info, nil
}

func (a *App) readProjectConfig() (Config, error) {
	var c Config
	if info, err := os.Lstat(a.metadataDir()); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return c, errors.New(".kioku must be a real directory")
		}
	} else if !os.IsNotExist(err) {
		return c, err
	}
	b, err := readRegular(filepath.Join(a.metadataDir(), "config"))
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err = decodeJSON(b, &c); err != nil {
		return c, fmt.Errorf(".kioku/config: %w", err)
	}
	origin, err := normalizeOrigin(c.Server)
	if err != nil {
		return c, err
	}
	c.Server = origin
	if !validNamespace(c.Namespace) {
		return c, errors.New(".kioku/config namespace must be organization/project")
	}
	return c, nil
}

func (a *App) descriptionFlag(f *flag.FlagSet) {
	a.description = nil
	f.Func("description", a.text("flag.description", nil), func(value string) error {
		a.description = &value
		return nil
	})
}

// Call under localLock when binding a directory; concurrent CLI calls cannot
// replace a different binding. Credentials are never serialized into this file.
func (a *App) saveProjectConfig() error {
	if !validNamespace(a.Config.Namespace) {
		return messageError("error.invalid_namespace", nil)
	}
	current, err := a.readProjectConfig()
	if err != nil {
		return err
	}
	if current.Server != "" && (current.Server != a.Config.Server || current.Namespace != a.Config.Namespace) {
		return errors.New("working directory is already bound to a different project")
	}
	if current.Server == "" {
		if err := a.checkUnboundMirror(); err != nil {
			return err
		}
		b, err := json.MarshalIndent(a.Config, "", "  ")
		if err != nil {
			return err
		}
		if err := atomicfile.Write(filepath.Join(a.metadataDir(), "config"), b, 0600); err != nil {
			return err
		}
	}
	return a.projectEntryResult(a.addProjectEntry(a.Config.Server, a.Config.Namespace, a.Dir, a.description), "the next pull will add the project entry")
}

func (a *App) removeProjectEntry() error {
	return a.projectEntryResult(a.deleteProjectEntry(), "remove the deleted project entry from projects.json after fixing the file")
}

type credentials struct {
	Server string `json:"server"`
	Token  string `json:"token"`
}

func (a *App) credentialPath() string {
	return filepath.Join(a.AuthDir, hashText(a.Config.Server)+".json")
}
func (a *App) loadCredentials() error {
	if info, err := os.Lstat(a.AuthDir); err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
		return messageError("error.auth_dir_type", nil)
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	b, err := readRegular(a.credentialPath())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var c credentials
	if err = decodeJSON(b, &c); err != nil {
		return err
	}
	if c.Server != a.Config.Server {
		return messageError("error.credential_origin", nil)
	}
	a.Config.Token = c.Token
	return nil
}
func (a *App) saveCredentials() error {
	if a.kind == credentialAgent {
		return errors.New("agent credentials cannot update human login state")
	}
	if a.AuthDir == "" {
		return errors.New("authentication directory is required")
	}
	if err := ensureDirectory(a.AuthDir); err != nil {
		return err
	}
	b, err := json.Marshal(credentials{Server: a.Config.Server, Token: a.Config.Token})
	if err != nil {
		return err
	}
	return atomicfile.Write(a.credentialPath(), b, 0600)
}
