package bash

import (
	"strings"
	"testing"
)

func TestGuard_M2_QuotedFlagsBypassedRegex(t *testing.T) {
	bypasses := []string{
		`rm "-rf" /`,
		`rm '-rf' /`,
		`rm "-rf" /*`,
		`rm "--recursive" --force /`,
	}
	for _, cmd := range bypasses {
		t.Run(cmd, func(t *testing.T) {
			if err := checkCommand(cmd); err == nil {
				t.Fatalf("M2: guard missed quoted-flags bypass: %q", cmd)
			}
		})
	}
}

func TestGuard_G1_LongFlagsBypassedRegex(t *testing.T) {
	bypasses := []string{
		`rm --recursive --force /`,
		`rm --force --recursive /`,
		`rm --recursive --force /*`,
	}
	for _, cmd := range bypasses {
		t.Run(cmd, func(t *testing.T) {
			if err := checkCommand(cmd); err == nil {
				t.Fatalf("G1: guard missed long-flag bypass: %q", cmd)
			}
		})
	}
}

func TestGuard_G3_DdToNonSdDevicesBypassed(t *testing.T) {
	bypasses := []string{
		`dd if=/dev/zero of=/dev/vda`,
		`dd if=/dev/zero of=/dev/xvda`,
		`dd if=/dev/zero of=/dev/mmcblk0`,
		`dd if=/dev/zero of=/dev/loop0`,
		`dd if=/dev/zero of=/dev/mem`,
		`dd if=/dev/zero of=/dev/kmem`,
		`dd if=/dev/zero of=/dev/ram0`,
	}
	for _, cmd := range bypasses {
		t.Run(cmd, func(t *testing.T) {
			if err := checkCommand(cmd); err == nil {
				t.Fatalf("G3: guard missed dangerous-device write: %q", cmd)
			}
		})
	}
}

func TestGuard_NoFalsePositives_LegitimateCommands(t *testing.T) {
	allowed := []string{
		`rm -rf ./build`,
		`git status`,
		`go test ./...`,
		`rm file.txt`,

		`rm "my file.txt"`,
		`rm "/tmp/some path/foo"`,
		`rm '/var/log/app.log'`,

		`echo "rm -rf /"`,
		`echo 'dd of=/dev/sda'`,
		`printf '%s\n' "rm -rf /"`,

		`pip install --upgrade pip`,
		`npm install --save-dev typescript`,
		`go mod tidy`,
		`docker run --rm -v /tmp/data:/data ubuntu echo hi`,
		`tar --create --file=archive.tar ./build`,

		`dd if=test.iso of=./image.bin bs=1M count=10`,
		`dd if=/dev/urandom of=./random.bin bs=4k count=1`,
		`dd if=somefile of=/dev/null`,

		`find . -name '*.log' | xargs rm`,
		`cat file.txt | awk '{print $1}' | sort | uniq -c`,
		`(cd /tmp && rm -rf cache_dir)`,
		`while read line; do echo "$line"; done < input.txt`,
		`for f in *.go; do gofmt -w "$f"; done`,

		"cat <<EOF\nhello\nworld\nEOF",
		`bash -c 'rm -rf "$HOME/.cache/myapp"'`,

		`rm -r ./testdata`,
		`rm -f ./single-file.tmp`,
		`rm -rf ./.git/index.lock`,
	}
	for _, cmd := range allowed {
		t.Run(cmd, func(t *testing.T) {
			if err := checkCommand(cmd); err != nil {
				t.Fatalf("FALSE POSITIVE: guard refused legitimate command %q: %v", cmd, err)
			}
		})
	}
}

func TestGuard_PreservesExistingDestructiveCoverage(t *testing.T) {
	stillBlocked := []string{
		`rm -rf /`,
		`rm -rf /*`,
		`RM -RF /`,
		`:(){ :|:& };:`,
		`mkfs.ext4 /dev/sda`,
		`dd if=/dev/zero of=/dev/sda`,
		`rm -r -f /`,
		`rm -f -r /`,
		`> /dev/sda`,
	}
	for _, cmd := range stillBlocked {
		t.Run(cmd, func(t *testing.T) {
			if err := checkCommand(cmd); err == nil {
				t.Fatalf("REGRESSION: guard now misses %q", cmd)
			}
		})
	}
}

var _ = strings.HasPrefix
