package kind

import "testing"

func TestRegisteredKindsHaveCompleteSchemas(t *testing.T) {
	for _, k := range All() {
		settings := k.Settings()
		for _, err := range CompletenessErrors(k.Name()+".settings", settings, k.DescribeSettings()) {
			t.Error(err)
		}
		for _, rowType := range k.RowTypes() {
			row := k.Row(rowType)
			for _, err := range CompletenessErrors(k.Name()+"."+rowType, row, k.DescribeRow(rowType)) {
				t.Error(err)
			}
		}
	}
}
