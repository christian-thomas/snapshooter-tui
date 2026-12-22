package tui

import (
	"reflect"
	"testing"
)

func TestFuzzyFilter(test *testing.T) {
	backups := []string{
		"2026-12-22 00:01 daily completed",
		"2026-12-21 00:00 daily weekly completed",
		"2026-12-01 00:01 daily monthly completed",
		"2026-11-30 00:00 daily weekly completed",
	}
	cases := map[string][]int{
		"":              {0, 1, 2, 3},
		"monthly":       {2},
		"mnthly":        {2},
		"monthly 12-01": {2},
		"weekly 11-30":  {3},
		"zzz":           {},
	}
	for term, expected := range cases {
		if matches := fuzzyFilter(term, backups); !reflect.DeepEqual(matches, expected) {
			test.Errorf("%q: got %v, want %v", term, matches, expected)
		}
	}
}

func TestPickerSkipsDisabledItems(test *testing.T) {
	pick := newPicker("Files", []pickItem{{label: "notes.txt", disabled: true}, {label: "shop.sql.gz"}})
	if _, selectable := pick.selectedIndex(); selectable {
		test.Errorf("a disabled item must not be selectable")
	}
	pick.input.SetValue("shop")
	pick.filter()
	if index, selectable := pick.selectedIndex(); !selectable || index != 1 {
		test.Errorf("got index %d selectable %v", index, selectable)
	}
}
