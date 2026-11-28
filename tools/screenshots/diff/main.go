// Command diff compares two directories of PNG captures and writes a review report.
package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"image"
	"image/color"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

//go:embed index.html
var reportHTML string

var reportTemplate = template.Must(template.New("report").Parse(reportHTML))

type report struct {
	Changed []string
	Same    int
	Missing []missingImage
}

type missingImage struct {
	Name, Side string
}

func (r report) Summary() string {
	return fmt.Sprintf("changed=%d same=%d missing=%d", len(r.Changed), r.Same, len(r.Missing))
}

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: diff BEFORE_DIR AFTER_DIR REPORT_DIR")
		os.Exit(2)
	}
	r, err := compareDirs(os.Args[1], os.Args[2], os.Args[3])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(r.Summary())
}

func pngNames(dir string) (map[string]bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool)
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".png" {
			continue
		}
		if !entry.Type().IsRegular() {
			return nil, fmt.Errorf("%s: not a regular file", filepath.Join(dir, entry.Name()))
		}
		names[entry.Name()] = true
	}
	return names, nil
}

func compareDirs(before, after, out string) (report, error) {
	var r report
	left, err := pngNames(before)
	if err != nil {
		return r, err
	}
	right, err := pngNames(after)
	if err != nil {
		return r, err
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		return r, err
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		return r, err
	}
	if len(entries) != 0 {
		return r, fmt.Errorf("report directory is not empty: %s", out)
	}
	all := maps.Clone(left)
	maps.Copy(all, right)
	for _, name := range slices.Sorted(maps.Keys(all)) {
		if !left[name] {
			r.Missing = append(r.Missing, missingImage{name, "before"})
			continue
		}
		if !right[name] {
			r.Missing = append(r.Missing, missingImage{name, "after"})
			continue
		}
		a, aBytes, err := readPNG(filepath.Join(before, name))
		if err != nil {
			return r, err
		}
		bBytes, err := os.ReadFile(filepath.Join(after, name))
		if err != nil {
			return r, err
		}
		// Identical bytes represent identical pixels since a decoded successfully.
		if bytes.Equal(aBytes, bBytes) {
			r.Same++
			continue
		}
		b, err := png.Decode(bytes.NewReader(bBytes))
		if err != nil {
			return r, fmt.Errorf("%s: %w", filepath.Join(after, name), err)
		}
		if samePixels(a, b) {
			r.Same++
			continue
		}
		if len(r.Changed) == 0 {
			for _, dir := range []string{"before", "after", "delta"} {
				if err := os.Mkdir(filepath.Join(out, dir), 0755); err != nil {
					return r, err
				}
			}
		}
		if err := os.WriteFile(filepath.Join(out, "before", name), aBytes, 0644); err != nil {
			return r, err
		}
		if err := os.WriteFile(filepath.Join(out, "after", name), bBytes, 0644); err != nil {
			return r, err
		}
		if err := writePNG(filepath.Join(out, "delta", name), delta(a, b)); err != nil {
			return r, err
		}
		r.Changed = append(r.Changed, name)
	}
	var html bytes.Buffer
	if err := reportTemplate.Execute(&html, r); err != nil {
		return r, err
	}
	return r, os.WriteFile(filepath.Join(out, "index.html"), html.Bytes(), 0644)
}

func readPNG(path string) (image.Image, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return img, data, nil
}

func writePNG(path string, img image.Image) error {
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		return err
	}
	return os.WriteFile(path, data.Bytes(), 0644)
}

func pixel(img image.Image, x, y int) color.NRGBA64 {
	c := img.At(x, y)
	if p, ok := c.(color.NRGBA); ok {
		return color.NRGBA64{R: uint16(p.R) * 257, G: uint16(p.G) * 257, B: uint16(p.B) * 257, A: uint16(p.A) * 257}
	}
	return color.NRGBA64Model.Convert(c).(color.NRGBA64)
}

func samePixels(a, b image.Image) bool {
	bounds := a.Bounds()
	if bounds != b.Bounds() {
		return false
	}
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if pixel(a, x, y) != pixel(b, x, y) {
				return false
			}
		}
	}
	return true
}

func delta(a, b image.Image) image.Image {
	rectA, rectB := a.Bounds(), b.Bounds()
	out := image.NewNRGBA(rectA.Union(rectB))
	for y := out.Rect.Min.Y; y < out.Rect.Max.Y; y++ {
		for x := out.Rect.Min.X; x < out.Rect.Max.X; x++ {
			p := image.Pt(x, y)
			inA, inB := p.In(rectA), p.In(rectB)
			if inA != inB || inA && pixel(a, x, y) != pixel(b, x, y) {
				out.SetNRGBA(x, y, color.NRGBA{R: 240, G: 38, B: 80, A: 255})
			} else if inA {
				c := pixel(a, x, y)
				out.SetNRGBA(x, y, color.NRGBA{R: uint8(c.R>>8) / 3, G: uint8(c.G>>8) / 3, B: uint8(c.B>>8) / 3, A: 255})
			}
		}
	}
	return out
}
