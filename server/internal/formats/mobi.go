package formats

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"

	"golang.org/x/text/encoding/charmap"
)

// MOBI / AZW3: PalmDB container, record 0 holds the MOBI header and the EXTH metadata block.
type mobiFile struct {
	data     []byte
	records  []uint32
	exth     map[uint32][][]byte
	fullName string
	firstImg uint32
	utf8     bool
	locale   uint32
}

func openMOBI(p string) (*mobiFile, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 512<<20))
	if err != nil {
		return nil, err
	}
	if len(data) < 86 || string(data[60:68]) != "BOOKMOBI" {
		return nil, errors.New("mobi: bad header")
	}
	n := int(binary.BigEndian.Uint16(data[76:78]))
	if 78+n*8 > len(data) {
		return nil, errors.New("mobi: truncated record list")
	}
	m := &mobiFile{data: data, exth: map[uint32][][]byte{}}
	for i := 0; i < n; i++ {
		m.records = append(m.records, binary.BigEndian.Uint32(data[78+i*8:]))
	}
	r0 := int(m.records[0])
	if r0+16+132 > len(data) || string(data[r0+16:r0+20]) != "MOBI" {
		return nil, errors.New("mobi: no MOBI header")
	}
	hdrLen := int(binary.BigEndian.Uint32(data[r0+20:]))
	m.utf8 = binary.BigEndian.Uint32(data[r0+28:]) == 65001
	nameOff := int(binary.BigEndian.Uint32(data[r0+84:]))
	nameLen := int(binary.BigEndian.Uint32(data[r0+88:]))
	if r0+nameOff+nameLen <= len(data) {
		m.fullName = m.str(data[r0+nameOff : r0+nameOff+nameLen])
	}
	m.locale = binary.BigEndian.Uint32(data[r0+92:])
	m.firstImg = binary.BigEndian.Uint32(data[r0+108:])
	flags := binary.BigEndian.Uint32(data[r0+128:])
	if flags&0x40 != 0 {
		e := r0 + 16 + hdrLen
		if e+12 <= len(data) && string(data[e:e+4]) == "EXTH" {
			count := int(binary.BigEndian.Uint32(data[e+8:]))
			pos := e + 12
			for i := 0; i < count && pos+8 <= len(data); i++ {
				typ := binary.BigEndian.Uint32(data[pos:])
				l := int(binary.BigEndian.Uint32(data[pos+4:]))
				if l < 8 || pos+l > len(data) {
					break
				}
				m.exth[typ] = append(m.exth[typ], data[pos+8:pos+l])
				pos += l
			}
		}
	}
	return m, nil
}

func (m *mobiFile) str(b []byte) string {
	if m.utf8 {
		return strings.TrimSpace(strings.ToValidUTF8(string(b), ""))
	}
	s, _ := charmap.Windows1252.NewDecoder().Bytes(b)
	return strings.TrimSpace(string(s))
}

func (m *mobiFile) first(t uint32) string {
	if v := m.exth[t]; len(v) > 0 {
		return m.str(v[0])
	}
	return ""
}

func (m *mobiFile) all(t uint32) []string {
	var out []string
	for _, v := range m.exth[t] {
		if s := m.str(v); s != "" {
			out = append(out, s)
		}
	}
	return out
}

var mobiLocales = map[uint32]string{4: "zh", 9: "en", 17: "ja", 18: "ko", 12: "fr", 7: "de", 25: "ru", 10: "es"}

func (m *mobiFile) record(i uint32) []byte {
	if int(i) >= len(m.records) {
		return nil
	}
	start := m.records[i]
	end := uint32(len(m.data))
	if int(i)+1 < len(m.records) {
		end = m.records[i+1]
	}
	if start >= end || int(end) > len(m.data) {
		return nil
	}
	return m.data[start:end]
}

func mobiMetadata(p string) (*Extracted, error) {
	m, err := openMOBI(p)
	if err != nil {
		return nil, err
	}
	e := &Extracted{Identifiers: map[string]string{}}
	e.Title = firstNonEmpty(m.first(503), m.fullName)
	for _, a := range m.all(100) {
		e.Authors = append(e.Authors, splitPeople(a)...)
	}
	for _, t := range m.all(108) {
		e.People = append(e.People, personRef(t, "translator"))
	}
	e.Publisher = m.first(101)
	e.Description = HTMLToText(m.first(103))
	e.ISBN = CleanISBN(m.first(104))
	e.Tags = m.all(105)
	e.Published = NormalizeDate(m.first(106))
	e.Language = NormalizeLanguage(m.first(524))
	if e.Language == "" {
		e.Language = mobiLocales[m.locale&0xFF]
	}
	return e, nil
}

func mobiCover(p string) ([]byte, string, error) {
	m, err := openMOBI(p)
	if err != nil {
		return nil, "", err
	}
	for _, t := range []uint32{201, 202} {
		if v := m.exth[t]; len(v) > 0 && len(v[0]) >= 4 {
			off := binary.BigEndian.Uint32(v[0])
			if b := m.record(m.firstImg + off); b != nil {
				if ext := imageExt(b); ext != "" {
					return append([]byte(nil), b...), ext, nil
				}
			}
		}
	}
	if m.firstImg > 0 && m.firstImg != 0xFFFFFFFF {
		if b := m.record(m.firstImg); b != nil {
			if ext := imageExt(b); ext != "" {
				return append([]byte(nil), b...), ext, nil
			}
		}
	}
	return nil, "", ErrNoCover
}
