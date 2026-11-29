package cli

import "io"

func (l cliLocale) printHelp(out io.Writer, key string) error {
	_, err := io.WriteString(out, l.text(key, nil))
	return err
}
