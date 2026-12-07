package gitrepo

import (
	"fmt"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// NativeCheckoutBranch creates (or switches to) a local branch, keeping the
// working tree intact. Additive to the native helpers; the existing functions
// (CloneRepo, NativeSync, NativePull, …) are unchanged.
func NativeCheckoutBranch(workdir, name string) error {
	if name == "" {
		return fmt.Errorf("gitrepo: empty branch name")
	}
	repo, wt, err := nativeOpen(workdir)
	if err != nil {
		return err
	}
	ref := plumbing.NewBranchReferenceName(name)
	if head, herr := repo.Head(); herr == nil && head.Name() == ref {
		return nil // already on it
	}
	opts := &git.CheckoutOptions{Branch: ref, Keep: true}
	if _, refErr := repo.Reference(ref, false); refErr != nil {
		opts.Create = true // branch doesn't exist yet
	}
	return wt.Checkout(opts)
}

// NativeCurrentBranch returns the short name of the currently checked-out
// branch (empty on a detached HEAD).
func NativeCurrentBranch(workdir string) (string, error) {
	repo, err := git.PlainOpen(workdir)
	if err != nil {
		return "", ErrNoNativeRepo
	}
	head, err := repo.Head()
	if err != nil {
		return "", err
	}
	if !head.Name().IsBranch() {
		return "", nil
	}
	return head.Name().Short(), nil
}
