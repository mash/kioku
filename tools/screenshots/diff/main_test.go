package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func putPNG(t *testing.T, dir, name string, img image.Image, level png.CompressionLevel) {
	t.Helper()
	var buf bytes.Buffer
	encoder := png.Encoder{CompressionLevel: level}
	if err := encoder.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestCompareDirs(t *testing.T) {
	before, after, out := t.TempDir(), t.TempDir(), t.TempDir()
	a := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	b := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	b.SetNRGBA(0, 0, color.NRGBA{R: 1})
	larger := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	putPNG(t, before, "same.png", a, png.NoCompression)
	putPNG(t, after, "same.png", a, png.BestCompression)
	putPNG(t, before, "pixel.png", a, png.DefaultCompression)
	putPNG(t, after, "pixel.png", b, png.DefaultCompression)
	putPNG(t, before, "size.png", a, png.DefaultCompression)
	putPNG(t, after, "size.png", larger, png.DefaultCompression)
	putPNG(t, before, "removed.png", a, png.DefaultCompression)
	putPNG(t, after, "added.png", a, png.DefaultCompression)

	r, err := compareDirs(before, after, out)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := r.Summary(), "changed=2 same=1 missing=2"; got != want {
		t.Fatalf("summary = %q, want %q", got, want)
	}
	page, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{r.Summary(), "added.png (missing from before)", "removed.png (missing from after)"} {
		if !bytes.Contains(page, []byte(want)) {
			t.Errorf("report missing %q", want)
		}
	}
	for _, name := range []string{"pixel.png", "size.png"} {
		for _, side := range []string{"before", "after", "delta"} {
			path := filepath.Join(side, name)
			if _, _, err := readPNG(filepath.Join(out, path)); err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(page, []byte(`src="`+filepath.ToSlash(path)+`"`)) {
				t.Errorf("report missing image %q", path)
			}
		}
	}
	diff, _, err := readPNG(filepath.Join(out, "delta", "size.png"))
	if err != nil {
		t.Fatal(err)
	}
	if got := color.NRGBAModel.Convert(diff.At(2, 0)).(color.NRGBA); got != (color.NRGBA{R: 240, G: 38, B: 80, A: 255}) {
		t.Errorf("added pixel not highlighted: %v", got)
	}
}

func TestCompareDirsRejectsCorruptPNG(t *testing.T) {
	before, after := t.TempDir(), t.TempDir()
	for _, dir := range []string{before, after} {
		if err := os.WriteFile(filepath.Join(dir, "bad.png"), []byte("not a PNG"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := compareDirs(before, after, t.TempDir()); err == nil || !strings.Contains(err.Error(), "bad.png") {
		t.Fatalf("expected an error for bad.png, got %v", err)
	}
}
