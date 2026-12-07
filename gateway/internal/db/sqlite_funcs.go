package db

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"math"
	"sort"

	sqlite "github.com/glebarez/go-sqlite"
)

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("gw_percentile", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		p, err := toFloat64(args[0])
		if err != nil {
			return nil, err
		}
		var raw string
		switch x := args[1].(type) {
		case string:
			raw = x
		case []byte:
			raw = string(x)
		case nil:
			return nil, nil
		default:
			return nil, fmt.Errorf("gw_percentile: %T", args[1])
		}
		var vals []*float64
		if err := json.Unmarshal([]byte(raw), &vals); err != nil {
			return nil, err
		}
		return percentileCont(p, vals), nil
	})
}

func percentileCont(p float64, vals []*float64) driver.Value {
	xs := make([]float64, 0, len(vals))
	for _, v := range vals {
		if v != nil {
			xs = append(xs, *v)
		}
	}
	if len(xs) == 0 || p < 0 || p > 1 {
		return nil
	}
	sort.Float64s(xs)
	pos := p * float64(len(xs)-1)
	lo := math.Floor(pos)
	hi := math.Ceil(pos)
	if lo == hi {
		return xs[int(lo)]
	}
	return xs[int(lo)] + (pos-lo)*(xs[int(hi)]-xs[int(lo)])
}
