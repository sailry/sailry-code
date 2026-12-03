package gitnode

import (
	"testing"
	"time"
)

func TestRepositoryReadTimeout(t *testing.T) {
	t.Parallel()
	if repositoryReadTimeout != 20*time.Second {
		t.Fatalf("repositoryReadTimeout = %s, want 20s", repositoryReadTimeout)
	}
}
