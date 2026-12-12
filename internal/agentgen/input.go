package agentgen

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/mash/kioku/internal/wiki"
)

const MaxInputBytes int64 = 256 << 20

var ErrInputTooLarge = errors.New("agent input exceeds 256 MiB")

type InputSpec struct {
	Session, Changed                                string
	JobID, Namespace, Language, InputURL, OutputURL string
	Wiki                                            map[string]string
	ViewPrompt                                      *string
	WikiPrompt                                      *string
}

func AgentPage(name string) bool { return wiki.ValidFile(name) && strings.HasPrefix(name, "wiki/") }

func BuildInput(spec InputSpec, w io.Writer) error { return buildInput(spec, w, MaxInputBytes) }
func buildInput(spec InputSpec, w io.Writer, limit int64) error {
	files := map[string]string{"JOB.md": JobMetadata(spec)}
	if spec.Session != "" {
		files["session.jsonl"] = spec.Session
	}
	if spec.WikiPrompt != nil {
		files["changed-sources.txt"] = spec.Changed
		files["WIKI.md"] = *spec.WikiPrompt
	}
	if spec.ViewPrompt != nil {
		files["VIEW.md"] = *spec.ViewPrompt
	}
	for name, body := range spec.Wiki {
		if AgentPage(name) {
			files[name] = body
		}
	}
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(&inputWriter{w: gz, remaining: limit})
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		body := files[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(body)), Typeflag: tar.TypeReg, ModTime: time.Unix(0, 0), Format: tar.FormatPAX}); err != nil {
			return err
		}
		if _, err := io.WriteString(tw, body); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

type inputWriter struct {
	w         io.Writer
	remaining int64
}

func (w *inputWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, ErrInputTooLarge
	}
	n, e := w.w.Write(p)
	w.remaining -= int64(n)
	return n, e
}
