package formats

import (
	"archive/zip"
	"io"
	"regexp"
	"strings"
)

var h2RE = regexp.MustCompile(`<h2>([^<]*)</h2>`)

// openEPUBFile returns the chapter headings of a converted TXT epub.
func openEPUBFile(p string) ([]string, error) {
	zr, err := zip.OpenReader(p)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var out []string
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, ".xhtml") && strings.Contains(f.Name, "/c") {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			for _, m := range h2RE.FindAllStringSubmatch(string(b), -1) {
				out = append(out, m[1])
			}
		}
	}
	return out, nil
}
