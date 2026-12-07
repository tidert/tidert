package bash

import "testing"

func TestPsNulSink(t *testing.T) {
	cases := []struct{ in, want string }{
		{`dir *.py 2>nul`, `dir *.py 2>$null`},
		{`cmd >nul`, `cmd >$null`},
		{`cmd 1>nul`, `cmd 1>$null`},
		{`cmd 2>NUL`, `cmd 2>$null`},
		{`cmd 2> nul`, `cmd 2> $null`},
		{`a 2>nul | b 2>nul`, `a 2>$null | b 2>$null`},
		{`gci 2>nul; echo done`, `gci 2>$null; echo done`},
		{`node --version 2>/dev/null`, `node --version 2>$null`},
		{`node --version >/dev/null`, `node --version >$null`},
		{`node --version >/dev/null 2>&1`, `node --version >$null 2>&1`},
		{`grep x f 2>/dev/null | wc -l`, `grep x f 2>$null | wc -l`},
		{`cmd 2> /dev/null`, `cmd 2> $null`},
		{`echo "2>nul"`, `echo "2>nul"`},
		{`echo x >nul.txt`, `echo x >nul.txt`},
		{`echo x >/dev/null.bak`, `echo x >/dev/null.bak`},
		{`cmd 2>&1`, `cmd 2>&1`},
		{`echo nul`, `echo nul`},
	}
	for _, c := range cases {
		if got := psNulSink(c.in); got != c.want {
			t.Errorf("psNulSink(%q)\n  got  %q\n  want %q", c.in, got, c.want)
		}
	}
}

func TestPsEnv(t *testing.T) {
	cases := []struct{ in, want string }{
		{`export FOO=bar`, `$env:FOO='bar'`},
		{`export NODE_ENV=production`, `$env:NODE_ENV='production'`},
		{`export FOO="a b"`, `$env:FOO="a b"`},
		{`export FOO='x'`, `$env:FOO='x'`},
		{`export FOO=bar && node x.js`, `$env:FOO='bar' && node x.js`},
		{`FOO=bar node -e "1"`, `$env:FOO='bar'; node -e "1"`},
		{`echo hi; export A=b`, `echo hi; $env:A='b'`},
		{`export PATH=$PATH:/x`, `export PATH=$PATH:/x`},
		{`node --version`, `node --version`},
		{`echo FOO=bar`, `echo FOO=bar`},
	}
	for _, c := range cases {
		if got := psEnv(c.in); got != c.want {
			t.Errorf("psEnv(%q)\n  got  %q\n  want %q", c.in, got, c.want)
		}
	}
}

func TestBashismHint(t *testing.T) {
	flagged := []string{
		`for f in a b c; do echo $f; done`,
		`if [ -d . ]; then echo yes; fi`,
		`[ -f go.mod ] && echo has`,
		`test -f go.mod`,
		`source venv/bin/activate`,
		`export PATH=$PATH:/x`,
		`while [ -e lock ]; do sleep 1; done`,
	}
	for _, c := range flagged {
		if bashismHint(c) == "" {
			t.Errorf("expected a bashism hint for: %q", c)
		}
	}
	clean := []string{
		`node --version`,
		`if ($x) { Write-Output ok }`,
		`foreach ($f in $list) { echo $f }`,
		`$env:FOO='bar'; node x.js`,
		`Get-ChildItem | Where-Object { $_ }`,
		`git status && echo done`,
		`echo "test -f is just text"`,
		`bash -c "for i in 1 2 3; do echo $i; done"`,
		`bash -c 'if [ -d . ]; then echo yes; fi'`,
		`sh -c "test -f x && echo y"`,
		`cmd /c "for %i in (1 2 3) do echo %i"`,
	}
	for _, c := range clean {
		if msg := bashismHint(c); msg != "" {
			t.Errorf("must NOT flag %q — got %q", c, msg)
		}
	}
}
