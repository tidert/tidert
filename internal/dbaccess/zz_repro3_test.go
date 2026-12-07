package dbaccess

import (
	"fmt"
	"testing"
)

func TestRepro_HideKeyword(t *testing.T) {
	ro := SecurityPolicy{Mode: "read_only"}
	rw := SecurityPolicy{Mode: "read_write", DeniedStatements: []string{"drop", "delete", "update"}}

	cases := []string{
		`SELECT 'a''b'`,
		`SELECT E'\''  , delete`,
		`SELECT E'\' , delete from t , \'' `,
	}
	for _, q := range cases {
		fmt.Printf("\n--- q=%q\n", q)
		fmt.Printf("    stripped=%q\n", stripSQL(q))
		fmt.Printf("    guard(read_only)=%v\n", guardStatement(q, ro))
		fmt.Printf("    guard(read_write+denied)=%v\n", guardStatement(q, rw))
	}
}
