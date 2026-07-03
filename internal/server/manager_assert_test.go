package server

import "github.com/zapprobr/zapgate/internal/wa"

// Compile-time proof that the real session manager still satisfies the full
// HTTP-facing Manager interface after Task 10's expansion.
var _ Manager = (*wa.Manager)(nil)
