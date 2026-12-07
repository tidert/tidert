package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"
)

const liteTimeLayout = "2006-01-02T15:04:05.000Z"

var liteTimeLayouts = []string{
	liteTimeLayout,
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02",
}

func liteTime(t time.Time) string {
	return t.UTC().Format(liteTimeLayout)
}

func parseLiteTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range liteTimeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("not a time: %q", s)
}

func liteArg(v any) (any, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case time.Time:
		return liteTime(x), nil
	case *time.Time:
		if x == nil {
			return nil, nil
		}
		return liteTime(*x), nil
	case time.Duration:
		return int64(x), nil
	case bool, string, []byte, int, int8, int16, int32, int64, uint8, uint16, uint32, float32, float64:
		return x, nil
	case uint:
		return int64(x), nil
	case uint64:
		return int64(x), nil
	case json.RawMessage:
		return string(x), nil
	case []time.Time:
		out := make([]string, len(x))
		for i, t := range x {
			out[i] = liteTime(t)
		}
		b, err := json.Marshal(out)
		return string(b), err
	case fmt.Stringer:
		if _, ok := v.(interface{ MarshalJSON() ([]byte, error) }); !ok {
			return x.String(), nil
		}
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, nil
		}
		return liteArg(rv.Elem().Interface())
	}
	switch rv.Kind() {
	case reflect.String:
		return rv.String(), nil
	case reflect.Bool:
		return rv.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(rv.Uint()), nil
	case reflect.Float32, reflect.Float64:
		return rv.Float(), nil
	case reflect.Slice, reflect.Array, reflect.Map, reflect.Struct:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return nil, nil
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		return string(b), nil
	}
	return v, nil
}

func assign(dest, src any) error {
	if s, ok := dest.(sql.Scanner); ok {
		if b, isBytes := src.([]byte); isBytes {
			src = string(b)
		}
		return s.Scan(src)
	}
	dv := reflect.ValueOf(dest)
	if dv.Kind() != reflect.Pointer || dv.IsNil() {
		return fmt.Errorf("destination %T is not a pointer", dest)
	}
	return assignValue(dv.Elem(), src)
}

func assignValue(dv reflect.Value, src any) error {
	if b, ok := src.([]byte); ok && dv.Type() != reflect.TypeOf([]byte(nil)) && dv.Type() != reflect.TypeOf(json.RawMessage(nil)) {
		src = string(b)
	}
	if dv.Kind() == reflect.Pointer {
		if src == nil {
			dv.Set(reflect.Zero(dv.Type()))
			return nil
		}
		nv := reflect.New(dv.Type().Elem())
		if s, ok := nv.Interface().(sql.Scanner); ok {
			if err := s.Scan(src); err != nil {
				return err
			}
			dv.Set(nv)
			return nil
		}
		if err := assignValue(nv.Elem(), src); err != nil {
			return err
		}
		dv.Set(nv)
		return nil
	}
	if dv.Kind() == reflect.Interface {
		if src == nil {
			dv.Set(reflect.Zero(dv.Type()))
			return nil
		}
		dv.Set(reflect.ValueOf(src))
		return nil
	}
	if src == nil {
		dv.Set(reflect.Zero(dv.Type()))
		return nil
	}
	if dv.Type() == reflect.TypeOf(time.Time{}) {
		switch x := src.(type) {
		case time.Time:
			dv.Set(reflect.ValueOf(x.UTC()))
			return nil
		case string:
			t, err := parseLiteTime(x)
			if err != nil {
				return err
			}
			dv.Set(reflect.ValueOf(t))
			return nil
		case int64:
			dv.Set(reflect.ValueOf(time.Unix(x, 0).UTC()))
			return nil
		}
		return fmt.Errorf("cannot read %T as a time", src)
	}
	if dv.Type() == reflect.TypeOf(time.Duration(0)) {
		n, err := toInt64(src)
		if err != nil {
			return err
		}
		dv.SetInt(n)
		return nil
	}
	switch dv.Kind() {
	case reflect.String:
		switch x := src.(type) {
		case string:
			dv.SetString(x)
		case time.Time:
			dv.SetString(liteTime(x))
		case float64:
			dv.SetString(strconv.FormatFloat(x, 'f', -1, 64))
		default:
			dv.SetString(fmt.Sprint(x))
		}
		return nil
	case reflect.Bool:
		switch x := src.(type) {
		case bool:
			dv.SetBool(x)
		case int64:
			dv.SetBool(x != 0)
		case float64:
			dv.SetBool(x != 0)
		case string:
			b, err := strconv.ParseBool(x)
			if err != nil {
				return err
			}
			dv.SetBool(b)
		default:
			return fmt.Errorf("cannot read %T as a bool", src)
		}
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := toInt64(src)
		if err != nil {
			return err
		}
		dv.SetInt(n)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := toInt64(src)
		if err != nil {
			return err
		}
		dv.SetUint(uint64(n))
		return nil
	case reflect.Float32, reflect.Float64:
		f, err := toFloat64(src)
		if err != nil {
			return err
		}
		dv.SetFloat(f)
		return nil
	case reflect.Slice:
		if dv.Type().Elem().Kind() == reflect.Uint8 {
			switch x := src.(type) {
			case []byte:
				dv.SetBytes(append([]byte(nil), x...))
			case string:
				dv.SetBytes([]byte(x))
			default:
				b, err := json.Marshal(x)
				if err != nil {
					return err
				}
				dv.SetBytes(b)
			}
			return nil
		}
		return jsonInto(dv, src)
	case reflect.Map, reflect.Struct, reflect.Array:
		return jsonInto(dv, src)
	}
	return fmt.Errorf("cannot read %T into %s", src, dv.Type())
}

func jsonInto(dv reflect.Value, src any) error {
	var raw []byte
	switch x := src.(type) {
	case string:
		raw = []byte(x)
	case []byte:
		raw = x
	default:
		return fmt.Errorf("cannot read %T into %s", src, dv.Type())
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		dv.Set(reflect.Zero(dv.Type()))
		return nil
	}
	nv := reflect.New(dv.Type())
	if err := json.Unmarshal(raw, nv.Interface()); err != nil {
		return err
	}
	dv.Set(nv.Elem())
	return nil
}

func toInt64(src any) (int64, error) {
	switch x := src.(type) {
	case int64:
		return x, nil
	case float64:
		return int64(math.Round(x)), nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64); err == nil {
			return n, nil
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0, err
		}
		return int64(math.Round(f)), nil
	}
	return 0, fmt.Errorf("cannot read %T as an integer", src)
}

func toFloat64(src any) (float64, error) {
	switch x := src.(type) {
	case float64:
		return x, nil
	case int64:
		return float64(x), nil
	case string:
		return strconv.ParseFloat(strings.TrimSpace(x), 64)
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	}
	return 0, fmt.Errorf("cannot read %T as a number", src)
}
