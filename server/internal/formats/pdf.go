package formats

import (
	"bytes"
	"encoding/hex"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"

	"bookhub/internal/model"
)

func personRef(name, role string) model.PersonRef { return model.PersonRef{Name: name, Role: role} }

// PDF metadata is read from the Info dictionary when it is stored uncompressed (most files); page
// count from the page tree's /Count. Compressed object streams yield no metadata (title = file name).
var (
	pdfInfoKeyRE = regexp.MustCompile(`/(Title|Author|Subject|CreationDate)\s*[(<]`)
	pdfCountRE   = regexp.MustCompile(`/Type\s*/Pages\b[^>]*?/Count\s+(\d+)|/Count\s+(\d+)[^>]*?/Type\s*/Pages\b`)
	pdfPageRE    = regexp.MustCompile(`/Type\s*/Page\b[^s]`)
)

func readPDFHeadTail(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	const max = 32 << 20
	if st.Size() <= max {
		return io.ReadAll(f)
	}
	head := make([]byte, 4<<20)
	n, _ := io.ReadFull(f, head)
	tail := make([]byte, 4<<20)
	f.Seek(-int64(len(tail)), io.SeekEnd)
	m, _ := io.ReadFull(f, tail)
	return append(head[:n], tail[:m]...), nil
}

func pdfMetadata(p string) (*Extracted, error) {
	b, err := readPDFHeadTail(p)
	if err != nil {
		return nil, err
	}
	e := &Extracted{Identifiers: map[string]string{}}
	for _, loc := range pdfInfoKeyRE.FindAllSubmatchIndex(b, -1) {
		raw := pdfStringAt(b, loc[1]-1)
		if raw == nil {
			continue
		}
		v := strings.TrimSpace(decodePDFString(raw))
		if v == "" {
			continue
		}
		switch string(b[loc[2]:loc[3]]) {
		case "Title":
			if e.Title == "" && !looksLikeJunkTitle(v) {
				e.Title = v
			}
		case "Author":
			if len(e.Authors) == 0 {
				e.Authors = splitPeople(v)
			}
		case "Subject":
			if e.Description == "" {
				e.Description = v
			}
		case "CreationDate":
			if e.Published == "" {
				v = strings.TrimPrefix(v, "D:")
				if len(v) >= 4 {
					e.Published = v[:4]
				}
			}
		}
	}
	count := 0
	for _, m := range pdfCountRE.FindAllSubmatch(b, -1) {
		s := string(m[1])
		if s == "" {
			s = string(m[2])
		}
		if n, err := strconv.Atoi(s); err == nil && n > count {
			count = n
		}
	}
	if count == 0 {
		count = len(pdfPageRE.FindAllIndex(b, -1))
	}
	e.PageCount = count
	return e, nil
}

// pdfStringAt returns the literal "(…)" (balanced parentheses, escapes) or hex "<…>" string at i.
func pdfStringAt(b []byte, i int) []byte {
	if b[i] == '<' {
		end := bytes.IndexByte(b[i:], '>')
		if end < 0 {
			return nil
		}
		return b[i : i+end+1]
	}
	depth := 0
	for j := i; j < len(b) && j-i < 4096; j++ {
		switch b[j] {
		case '\\':
			j++
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return b[i : j+1]
			}
		}
	}
	return nil
}

func looksLikeJunkTitle(v string) bool {
	l := strings.ToLower(v)
	return l == "untitled" || strings.HasSuffix(l, ".doc") || strings.HasSuffix(l, ".docx") || strings.HasPrefix(l, "microsoft word")
}

func decodePDFString(raw []byte) string {
	var out []byte
	if len(raw) > 0 && raw[0] == '<' {
		h := bytes.Map(func(r rune) rune {
			if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
				return -1
			}
			return r
		}, raw[1:len(raw)-1])
		if len(h)%2 == 1 {
			h = append(h, '0')
		}
		out, _ = hex.DecodeString(string(h))
	} else {
		s := raw[1 : len(raw)-1]
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c != '\\' || i+1 >= len(s) {
				out = append(out, c)
				continue
			}
			i++
			switch s[i] {
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case '\r', '\n':
			default:
				if s[i] >= '0' && s[i] <= '7' {
					v := 0
					j := 0
					for ; j < 3 && i+j < len(s) && s[i+j] >= '0' && s[i+j] <= '7'; j++ {
						v = v*8 + int(s[i+j]-'0')
					}
					out = append(out, byte(v))
					i += j - 1
				} else {
					out = append(out, s[i])
				}
			}
		}
	}
	if len(out) >= 2 && out[0] == 0xFE && out[1] == 0xFF {
		u := make([]uint16, 0, len(out)/2)
		for i := 2; i+1 < len(out); i += 2 {
			u = append(u, uint16(out[i])<<8|uint16(out[i+1]))
		}
		return string(utf16.Decode(u))
	}
	// PDFDocEncoding ≈ Latin-1 for the printable range
	r := make([]rune, len(out))
	for i, c := range out {
		r[i] = rune(c)
	}
	return string(r)
}
