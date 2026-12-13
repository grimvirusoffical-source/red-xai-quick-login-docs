package racore

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"redx/box"
)

// The codec maps Go structs to RedX Box records and back, so business data is stored as real
// Box text in the RedX file types from SPEC §20 (not as JSON blobs).
//
// Struct tags:
//
//	`rx:"Email"`            field "Email"; string, bool, int, int64, float64, []string, []int64
//	`rx:"Seat,boxes"`       []T, one Box entry per element named "Seat" with [ID=n]; T has a field tagged `rx:",id"`
//	`rx:",id"`              int64 holding the record/entry id (not stored as a field)
//
// Every field is always written so a record is self-describing; missing fields decode to zero.
const maxExactInt = 1 << 53

var errCodec = errors.New("codec")

func cerr(format string, a ...interface{}) error {
	return fmt.Errorf("%w: %s", errCodec, fmt.Sprintf(format, a...))
}

type fieldInfo struct {
	idx   int
	name  string
	boxes bool
	isID  bool
}

func fieldsOf(t reflect.Type) ([]fieldInfo, error) {
	var out []fieldInfo
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag, ok := f.Tag.Lookup("rx")
		if !ok || tag == "-" {
			continue
		}
		parts := strings.Split(tag, ",")
		fi := fieldInfo{idx: i, name: parts[0]}
		for _, p := range parts[1:] {
			switch p {
			case "id":
				fi.isID = true
			case "boxes":
				fi.boxes = true
			default:
				return nil, cerr("unknown tag option %q on %s", p, f.Name)
			}
		}
		if !fi.isID && fi.name == "" {
			return nil, cerr("field %s has an empty rx name", f.Name)
		}
		out = append(out, fi)
	}
	return out, nil
}

// Encode turns a struct (or pointer to struct) into a Box body.
func Encode(v interface{}) (*box.Box, error) {
	rv := reflect.Indirect(reflect.ValueOf(v))
	if rv.Kind() != reflect.Struct {
		return nil, cerr("Encode needs a struct, got %T", v)
	}
	fs, err := fieldsOf(rv.Type())
	if err != nil {
		return nil, err
	}
	b := box.NewBox()
	for _, fi := range fs {
		if fi.isID {
			continue
		}
		fv := rv.Field(fi.idx)
		if fi.boxes {
			if fv.Kind() != reflect.Slice {
				return nil, cerr("%s: boxes needs a slice", fi.name)
			}
			for i := 0; i < fv.Len(); i++ {
				el := fv.Index(i)
				child, err := Encode(el.Interface())
				if err != nil {
					return nil, err
				}
				id, err := idOf(el)
				if err != nil {
					return nil, err
				}
				b.Put(box.NewEntry(fi.name, &id, box.BoxValue(child)))
			}
			continue
		}
		val, err := toValue(fv)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", fi.name, err)
		}
		b.Put(box.NewEntry(fi.name, nil, val))
	}
	return b, nil
}

func idOf(v reflect.Value) (int64, error) {
	fs, err := fieldsOf(v.Type())
	if err != nil {
		return 0, err
	}
	for _, fi := range fs {
		if fi.isID {
			return v.Field(fi.idx).Int(), nil
		}
	}
	return 0, cerr("%s has no id field", v.Type())
}

func toValue(fv reflect.Value) (box.Value, error) {
	switch fv.Kind() {
	case reflect.String:
		return box.String(fv.String()), nil
	case reflect.Bool:
		return box.Bool(fv.Bool()), nil
	case reflect.Int, reflect.Int32, reflect.Int64:
		n := fv.Int()
		if n > maxExactInt || n < -maxExactInt {
			return box.Value{}, cerr("integer %d does not fit a Box number exactly", n)
		}
		return box.Int(n), nil
	case reflect.Float64:
		return box.Number(fv.Float()), nil
	case reflect.Slice:
		var vs []box.Value
		for i := 0; i < fv.Len(); i++ {
			ev, err := toValue(fv.Index(i))
			if err != nil {
				return box.Value{}, err
			}
			vs = append(vs, ev)
		}
		return box.Array(vs...), nil
	}
	return box.Value{}, cerr("unsupported type %s", fv.Type())
}

// DecodeRecord fills out (a pointer to struct) from b. id is stored in the field tagged `rx:",id"`.
func DecodeRecord(id int64, b *box.Box, out interface{}) error {
	rv := reflect.ValueOf(out)
	if rv.Kind() != reflect.Ptr || rv.Elem().Kind() != reflect.Struct {
		return cerr("Decode needs a pointer to struct, got %T", out)
	}
	return decodeStruct(id, b, rv.Elem())
}

func decodeStruct(id int64, b *box.Box, rv reflect.Value) error {
	fs, err := fieldsOf(rv.Type())
	if err != nil {
		return err
	}
	for _, fi := range fs {
		fv := rv.Field(fi.idx)
		if fi.isID {
			fv.SetInt(id)
			continue
		}
		if fi.boxes {
			et := fv.Type().Elem()
			slice := reflect.MakeSlice(fv.Type(), 0, 0)
			for _, e := range b.Entries() {
				if e.Key != fi.name {
					continue
				}
				eid, _ := e.ID()
				if e.Value.Kind != box.KindBox || e.Value.Box == nil {
					return cerr("%s is not a box", fi.name)
				}
				el := reflect.New(et).Elem()
				if err := decodeStruct(eid, e.Value.Box, el); err != nil {
					return err
				}
				slice = reflect.Append(slice, el)
			}
			fv.Set(slice)
			continue
		}
		e := b.Get(fi.name, 0, false)
		if e == nil || e.Value.IsNell() {
			continue
		}
		if err := fromValue(e.Value, fv); err != nil {
			return fmt.Errorf("%s: %w", fi.name, err)
		}
	}
	return nil
}

func fromValue(v box.Value, fv reflect.Value) error {
	switch fv.Kind() {
	case reflect.String:
		s, ok := v.Text()
		if !ok {
			return cerr("expected string, got %s", v.Kind)
		}
		fv.SetString(s)
	case reflect.Bool:
		if v.Kind != box.KindBool {
			return cerr("expected bool, got %s", v.Kind)
		}
		fv.SetBool(v.Bool)
	case reflect.Int, reflect.Int32, reflect.Int64:
		f, ok := v.Float()
		if !ok {
			return cerr("expected number, got %s", v.Kind)
		}
		n := int64(f)
		if float64(n) != f {
			return cerr("expected integer, got %v", f)
		}
		fv.SetInt(n)
	case reflect.Float64:
		f, ok := v.Float()
		if !ok {
			return cerr("expected number, got %s", v.Kind)
		}
		fv.SetFloat(f)
	case reflect.Slice:
		if v.Kind != box.KindArray {
			return cerr("expected array, got %s", v.Kind)
		}
		s := reflect.MakeSlice(fv.Type(), len(v.Arr), len(v.Arr))
		for i, ev := range v.Arr {
			if err := fromValue(ev, s.Index(i)); err != nil {
				return err
			}
		}
		fv.Set(s)
	default:
		return cerr("unsupported type %s", fv.Type())
	}
	return nil
}
