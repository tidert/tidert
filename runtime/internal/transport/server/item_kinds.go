package server

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/application/agentrun"
)

type itemResolver func(d *Daemon, ctx context.Context, callerUser, callerSession, ref string) (agentrun.ItemRef, error)

var (
	itemKinds     = map[string]itemResolver{}
	itemKindNames []string
)

func registerItemKind(r itemResolver, kinds ...string) {
	for _, k := range kinds {
		itemKinds[k] = r
	}
	if len(kinds) > 0 {
		itemKindNames = append(itemKindNames, kinds[0])
		sort.Strings(itemKindNames)
	}
}

func itemKindList() string {
	n := len(itemKindNames)
	if n == 0 {
		return "a registered kind"
	}
	if n == 1 {
		return itemKindNames[0]
	}
	return strings.Join(itemKindNames[:n-1], ", ") + " or " + itemKindNames[n-1]
}

func init() {
	registerItemKind(func(d *Daemon, ctx context.Context, callerUser, callerSession, ref string) (agentrun.ItemRef, error) {
		wd := d.previewWorkdir(callerSession)
		if wd == "" {
			return agentrun.ItemRef{}, fmt.Errorf("this session has no workspace to preview")
		}
		root := strings.Trim(filepath.ToSlash(ref), "/")
		entry := resolvePreviewEntryAt(wd, root)
		if entry == "" {
			return agentrun.ItemRef{}, fmt.Errorf("no built site in %q: build it first (e.g. npm run build) so it has an index.html", ref)
		}
		title := path.Base(root)
		if root == "" || title == "." {
			title = path.Base(path.Dir(entry))
		}
		return agentrun.ItemRef{Kind: "preview", ID: root, Title: title, Excerpt: entry}, nil
	}, "preview")
}
