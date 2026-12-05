package geodata

import (
	"fmt"
	"testing"
)

// The catalog response is intentionally complete so the existing dashboard can
// search locally. Only the preview of an individual category is paginated.
func TestBrowseLargeCatalogAndPreviewBoundaries(t *testing.T) {
	const categories = 1000
	const items = 405
	var data []byte
	for i := categories - 1; i >= 0; i-- {
		entry := field(1, []byte(fmt.Sprintf("GROUP-%04d", i)))
		count := 1
		if i == 500 {
			count = items
		}
		for j := 0; j < count; j++ {
			item := append(intfield(1, 2), field(2, []byte(fmt.Sprintf("item-%04d-%04d.example.test", i, j)))...)
			entry = append(entry, field(2, item)...)
		}
		data = append(data, field(1, entry)...)
	}

	catalog, err := Browse("geosite.dat", data, "", 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	if catalog.Total != categories || len(catalog.Categories) != categories || len(catalog.Items) != 0 {
		t.Fatalf("unexpected catalog counts: total=%d categories=%d items=%d", catalog.Total, len(catalog.Categories), len(catalog.Items))
	}
	for i, category := range catalog.Categories {
		want := fmt.Sprintf("group-%04d", i)
		count := 1
		if i == 500 {
			count = items
		}
		if category.Tag != want || category.Count != count {
			t.Fatalf("category %d: got %+v, want %s with %d items", i, category, want, count)
		}
	}

	for _, offset := range []int{0, 1, 199, 200, 400, 404, 405, 406, int(^uint(0) >> 1)} {
		t.Run(fmt.Sprintf("offset_%d", offset), func(t *testing.T) {
			page, err := Browse("geosite.dat", data, "GROUP-0500", offset, 200)
			if err != nil {
				t.Fatal(err)
			}
			wantCount := 0
			if offset < items {
				wantCount = min(200, items-offset)
			}
			if page.Total != items || len(page.Items) != wantCount || len(page.Categories) != 0 {
				t.Fatalf("unexpected page counts: total=%d items=%d categories=%d", page.Total, len(page.Items), len(page.Categories))
			}
			for i, item := range page.Items {
				want := fmt.Sprintf("domain:item-0500-%04d.example.test", offset+i)
				if item != want {
					t.Fatalf("item %d: got %q, want %q", i, item, want)
				}
			}
		})
	}
}

func TestBrowseRejectsInvalidPageParameters(t *testing.T) {
	item := append(intfield(1, 2), field(2, []byte("example.test"))...)
	data := field(1, append(field(1, []byte("EXAMPLE")), field(2, item)...))
	cases := []struct {
		tag           string
		offset, limit int
	}{
		{"example", -1, 200},
		{"example", 0, 0},
		{"example", 0, 201},
		{"example", 0, -1},
		{"../example", 0, 200},
		{"example\n", 0, 200},
		{"missing", 0, 200},
	}
	for _, tc := range cases {
		page, err := Browse("geosite.dat", data, tc.tag, tc.offset, tc.limit)
		if err == nil || page.Total != 0 || len(page.Items) != 0 || len(page.Categories) != 0 {
			t.Fatalf("accepted invalid page %+v: %+v, %v", tc, page, err)
		}
	}

	duplicate := append(append([]byte(nil), data...), field(1, append(field(1, []byte("example")), field(2, item)...))...)
	if _, err := Browse("geosite.dat", duplicate, "example", 0, 200); err == nil {
		t.Fatal("case-insensitive duplicate accepted")
	}
}
