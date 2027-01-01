//go:build !unix

package pypi

import "testing"

func blockUntilSignalled(t *testing.T, _ string) {
	t.Fatal("interrupt tests need Unix signals")
}
