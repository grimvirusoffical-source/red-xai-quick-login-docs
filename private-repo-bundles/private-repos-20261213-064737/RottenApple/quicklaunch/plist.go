package quicklaunch

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
)

// ParsePlist parses an Info.plist in XML or binary ("bplist00") form into map/slice/string/
// int64/float64/bool/[]byte values. It exists because the standard library has no plist parser.
// Dates become strings. Depth and object counts are bounded; input is untrusted.
func ParsePlist(b []byte) (map[string]interface{}, error) {
	var v interface{}
	var err error
	switch {
	case bytes.HasPrefix(b, []byte("bplist00")):
		v, err = parseBinaryPlist(b)
	case bytes.Contains(b[:min(len(b), 2048)], []byte("<plist")) || bytes.HasPrefix(bytes.TrimSpace(b), []byte("<?xml")):
		v, err = parseXMLPlist(b)
	default:
		return nil, errors.New("not a property list")
	}
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil, errors.New("top-level plist value is not a dictionary")
	}
	return m, nil
}

const plistMaxDepth = 32

// ---- XML

func parseXMLPlist(b []byte) (interface{}, error) {
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = true
	// find <plist>
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("plist xml: %w", err)
		}
		if se, ok := tok.(xml.StartElement); ok {
			if se.Name.Local != "plist" {
				return nil, errors.New("plist xml: root element is not <plist>")
			}
			break
		}
	}
	v, err := xmlValue(dec, 0)
	if err != nil {
		return nil, fmt.Errorf("plist xml: %w", err)
	}
	return v, nil
}

func nextStart(dec *xml.Decoder) (*xml.StartElement, error) {
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return &t, nil
		case xml.EndElement:
			return nil, nil
		}
	}
}

func xmlValue(dec *xml.Decoder, depth int) (interface{}, error) {
	if depth > plistMaxDepth {
		return nil, errors.New("nested too deeply")
	}
	se, err := nextStart(dec)
	if err != nil {
		return nil, err
	}
	if se == nil {
		return nil, errors.New("missing value")
	}
	return xmlElement(dec, *se, depth)
}

func xmlText(dec *xml.Decoder) (string, error) {
	var sb strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.CharData:
			sb.Write(t)
			if sb.Len() > 16<<20 {
				return "", errors.New("text too large")
			}
		case xml.EndElement:
			return sb.String(), nil
		case xml.StartElement:
			return "", errors.New("unexpected element in text")
		}
	}
}

func xmlElement(dec *xml.Decoder, se xml.StartElement, depth int) (interface{}, error) {
	switch se.Name.Local {
	case "dict":
		m := map[string]interface{}{}
		for {
			k, err := nextStart(dec)
			if err != nil {
				return nil, err
			}
			if k == nil {
				return m, nil
			}
			if k.Name.Local != "key" {
				return nil, errors.New("dict expects <key>")
			}
			key, err := xmlText(dec)
			if err != nil {
				return nil, err
			}
			v, err := xmlValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			if len(m) > 100000 {
				return nil, errors.New("dict too large")
			}
			m[key] = v
		}
	case "array":
		var arr []interface{}
		for {
			e, err := nextStart(dec)
			if err != nil {
				return nil, err
			}
			if e == nil {
				return arr, nil
			}
			if depth+1 > plistMaxDepth {
				return nil, errors.New("nested too deeply")
			}
			v, err := xmlElement(dec, *e, depth+1)
			if err != nil {
				return nil, err
			}
			if len(arr) > 100000 {
				return nil, errors.New("array too large")
			}
			arr = append(arr, v)
		}
	case "string", "date":
		return xmlText(dec)
	case "key":
		return xmlText(dec)
	case "integer":
		s, err := xmlText(dec)
		if err != nil {
			return nil, err
		}
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return nil, err
		}
		return n, nil
	case "real":
		s, err := xmlText(dec)
		if err != nil {
			return nil, err
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return nil, err
		}
		return f, nil
	case "true", "false":
		if _, err := xmlText(dec); err != nil {
			return nil, err
		}
		return se.Name.Local == "true", nil
	case "data":
		s, err := xmlText(dec)
		if err != nil {
			return nil, err
		}
		return []byte(strings.Join(strings.Fields(s), "")), nil
	}
	return nil, fmt.Errorf("unknown plist element <%s>", se.Name.Local)
}

// ---- binary

type bplist struct {
	b       []byte
	offs    []uint64
	refSize int
	n       int
	budget  int
}

func parseBinaryPlist(b []byte) (interface{}, error) {
	if len(b) < 8+32 {
		return nil, errors.New("bplist too short")
	}
	t := b[len(b)-32:]
	offSize := int(t[6])
	refSize := int(t[7])
	numObj := binary.BigEndian.Uint64(t[8:16])
	top := binary.BigEndian.Uint64(t[16:24])
	tableOff := binary.BigEndian.Uint64(t[24:32])
	if offSize < 1 || offSize > 8 || refSize < 1 || refSize > 8 {
		return nil, errors.New("bplist: bad trailer sizes")
	}
	if numObj == 0 || numObj > 1<<20 || top >= numObj {
		return nil, errors.New("bplist: bad object count")
	}
	end := uint64(len(b) - 32)
	if tableOff < 8 || tableOff > end || numObj*uint64(offSize) > end-tableOff {
		return nil, errors.New("bplist: bad offset table")
	}
	p := &bplist{b: b[:end], refSize: refSize, n: int(numObj), budget: 1 << 20}
	p.offs = make([]uint64, numObj)
	for i := range p.offs {
		o := readUint(b[tableOff+uint64(i*offSize):], offSize)
		if o < 8 || o >= end {
			return nil, errors.New("bplist: object offset out of range")
		}
		p.offs[i] = o
	}
	return p.object(int(top), 0)
}

func readUint(b []byte, n int) uint64 {
	var v uint64
	for i := 0; i < n; i++ {
		v = v<<8 | uint64(b[i])
	}
	return v
}

func (p *bplist) lenAndStart(off uint64, low byte) (int, uint64, error) {
	if low != 0xF {
		return int(low), off + 1, nil
	}
	if off+1 >= uint64(len(p.b)) {
		return 0, 0, errors.New("bplist: truncated length")
	}
	m := p.b[off+1]
	if m>>4 != 0x1 {
		return 0, 0, errors.New("bplist: bad length marker")
	}
	sz := 1 << (m & 0xF)
	if sz > 8 || off+2+uint64(sz) > uint64(len(p.b)) {
		return 0, 0, errors.New("bplist: truncated length")
	}
	v := readUint(p.b[off+2:], sz)
	if v > 1<<28 {
		return 0, 0, errors.New("bplist: length too large")
	}
	return int(v), off + 2 + uint64(sz), nil
}

func (p *bplist) object(idx, depth int) (interface{}, error) {
	if depth > plistMaxDepth {
		return nil, errors.New("bplist: nested too deeply")
	}
	p.budget--
	if p.budget < 0 {
		return nil, errors.New("bplist: too many objects")
	}
	if idx < 0 || idx >= p.n {
		return nil, errors.New("bplist: bad object reference")
	}
	off := p.offs[idx]
	m := p.b[off]
	hi, low := m>>4, m&0xF
	switch hi {
	case 0x0:
		switch low {
		case 0x8:
			return false, nil
		case 0x9:
			return true, nil
		case 0x0:
			return nil, nil
		}
		return nil, errors.New("bplist: bad simple object")
	case 0x1:
		sz := 1 << low
		if sz > 8 || off+1+uint64(sz) > uint64(len(p.b)) {
			return nil, errors.New("bplist: bad int")
		}
		return int64(readUint(p.b[off+1:], sz)), nil
	case 0x2:
		sz := 1 << low
		if (sz != 4 && sz != 8) || off+1+uint64(sz) > uint64(len(p.b)) {
			return nil, errors.New("bplist: bad real")
		}
		if sz == 4 {
			return float64(math.Float32frombits(uint32(readUint(p.b[off+1:], 4)))), nil
		}
		return math.Float64frombits(readUint(p.b[off+1:], 8)), nil
	case 0x3:
		return "date", nil
	case 0x4, 0x5, 0x6:
		n, start, err := p.lenAndStart(off, low)
		if err != nil {
			return nil, err
		}
		unit := 1
		if hi == 0x6 {
			unit = 2
		}
		if uint64(n)*uint64(unit) > uint64(len(p.b))-start {
			return nil, errors.New("bplist: truncated data")
		}
		raw := p.b[start : start+uint64(n*unit)]
		switch hi {
		case 0x4:
			return append([]byte(nil), raw...), nil
		case 0x5:
			return string(raw), nil
		default:
			u := make([]uint16, n)
			for i := range u {
				u[i] = binary.BigEndian.Uint16(raw[i*2:])
			}
			return string(utf16.Decode(u)), nil
		}
	case 0x8:
		return "uid", nil
	case 0xA, 0xD:
		n, start, err := p.lenAndStart(off, low)
		if err != nil {
			return nil, err
		}
		cnt := n
		if hi == 0xD {
			cnt = n * 2
		}
		if uint64(cnt)*uint64(p.refSize) > uint64(len(p.b))-start {
			return nil, errors.New("bplist: truncated container")
		}
		ref := func(i int) int { return int(readUint(p.b[start+uint64(i*p.refSize):], p.refSize)) }
		if hi == 0xA {
			arr := make([]interface{}, 0, n)
			for i := 0; i < n; i++ {
				v, err := p.object(ref(i), depth+1)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			return arr, nil
		}
		m := make(map[string]interface{}, n)
		for i := 0; i < n; i++ {
			k, err := p.object(ref(i), depth+1)
			if err != nil {
				return nil, err
			}
			ks, ok := k.(string)
			if !ok {
				return nil, errors.New("bplist: non-string dictionary key")
			}
			v, err := p.object(ref(n+i), depth+1)
			if err != nil {
				return nil, err
			}
			m[ks] = v
		}
		return m, nil
	}
	return nil, fmt.Errorf("bplist: unsupported object type %#x", hi)
}

func plistString(m map[string]interface{}, key string) string {
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func plistStrings(m map[string]interface{}, key string) []string {
	var out []string
	if a, ok := m[key].([]interface{}); ok {
		for _, e := range a {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}
