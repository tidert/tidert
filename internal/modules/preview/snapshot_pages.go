package preview

import (
	"fmt"
	"strconv"
	"strings"
)

// resolveSnapshotPages turns tool params into an ordered page list.
// wantAll means expand to 1..min(pageCount, max) after the first capture.
func resolveSnapshotPages(pages string, page int) (list []int, wantAll bool, err error) {
	pages = strings.TrimSpace(pages)
	if pages == "" {
		if page < 0 {
			return nil, false, fmt.Errorf("page must be >= 1")
		}
		if page == 0 {
			return []int{1}, false, nil
		}
		return []int{page}, false, nil
	}
	if strings.EqualFold(pages, "all") {
		return []int{1}, true, nil
	}
	list, err = parsePageSpec(pages)
	if err != nil {
		return nil, false, err
	}
	if len(list) == 0 {
		return []int{1}, false, nil
	}
	return list, false, nil
}

func parsePageSpec(spec string) ([]int, error) {
	seen := map[int]bool{}
	var out []int
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "-") {
			a, b, ok := strings.Cut(part, "-")
			if !ok {
				return nil, fmt.Errorf("invalid pages range %q", part)
			}
			lo, err1 := strconv.Atoi(strings.TrimSpace(a))
			hi, err2 := strconv.Atoi(strings.TrimSpace(b))
			if err1 != nil || err2 != nil || lo < 1 || hi < lo {
				return nil, fmt.Errorf("invalid pages range %q", part)
			}
			for n := lo; n <= hi; n++ {
				if !seen[n] {
					seen[n] = true
					out = append(out, n)
				}
			}
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("invalid page %q", part)
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out, nil
}

func expandAllPages(pageCount, maxPages int) []int {
	if pageCount < 1 {
		pageCount = 1
	}
	n := pageCount
	if n > maxPages {
		n = maxPages
	}
	out := make([]int, n)
	for i := 0; i < n; i++ {
		out[i] = i + 1
	}
	return out
}

func clampPages(pages []int, pageCount, maxPages int) []int {
	if pageCount < 1 {
		pageCount = 1
	}
	seen := map[int]bool{}
	var out []int
	for _, p := range pages {
		if p < 1 || p > pageCount || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
		if len(out) >= maxPages {
			break
		}
	}
	if len(out) == 0 {
		return []int{1}
	}
	return out
}
