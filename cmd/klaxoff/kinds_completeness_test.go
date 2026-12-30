package main

import (
	"testing"

	"github.com/nigel-42/klaxoff/internal/kind"
)

func TestCompiledKindsHaveCompleteSchemas(t *testing.T) {
	if len(kind.All()) < 4 {
		t.Fatalf("registered kinds = %d", len(kind.All()))
	}
	for _, k := range kind.All() {
		for _, err := range kind.CompletenessErrors(k.Name()+".settings", k.Settings(), k.DescribeSettings()) {
			t.Error(err)
		}
		for _, rowType := range k.RowTypes() {
			for _, err := range kind.CompletenessErrors(k.Name()+"."+rowType, k.Row(rowType), k.DescribeRow(rowType)) {
				t.Error(err)
			}
		}
	}
}
