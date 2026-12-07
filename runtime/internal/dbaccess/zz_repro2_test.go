package dbaccess

import (
	"fmt"
	"testing"
)

func TestRepro_FailOpenHunt(t *testing.T) {
	rw := SecurityPolicy{Mode: "read_write", DeniedStatements: []string{"drop", "delete"}}
	ro := SecurityPolicy{Mode: "read_only"}

	cases := []string{
		`SELECT 'a\' , drop`,
		`SELECT '\'; drop table x`,
		`SELECT E'\' ; SELECT 1`,
		`SELECT 'foo\' || drop_me`,
		`SELECT 1 /* ' */ ; drop table y`,
		`SELECT '' drop ''`,
		`SELECT 1; DROP TABLE z`,
	}
	for _, q := range cases {
		fmt.Printf("\n--- q=%q\n", q)
		fmt.Printf("    stripped=%q\n", stripSQL(q))
		fmt.Printf("    split=%#v\n", splitStatements(stripSQL(q)))
		fmt.Printf("    guard(read_write+denied)=%v\n", guardStatement(q, rw))
		fmt.Printf("    guard(read_only)=%v\n", guardStatement(q, ro))
	}
}
