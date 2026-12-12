package wiki

import (
	"fmt"
	"regexp"

	"github.com/mash/kioku/internal/source"
)

var outputPath = regexp.MustCompile(`^wiki/[a-z0-9][a-z0-9-]*\.md$`)

func ValidatePages(pages map[string]string) error {
	if _, ok := pages["wiki/index.md"]; !ok {
		return fmt.Errorf("wiki/index.md: required page missing")
	}
	for name := range pages {
		if !outputPath.MatchString(name) || !ValidFile(name) {
			return fmt.Errorf("%s: invalid wiki filename", name)
		}
	}
	return nil
}

func SourceURL(body string) (string, error) {
	metadata, err := source.Frontmatter(body)
	if err != nil {
		return "", err
	}
	return source.FrontmatterSourceURL(metadata)
}
