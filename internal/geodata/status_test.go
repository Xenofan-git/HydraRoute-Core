package geodata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInspectStoreReportsTransactionAndGeneration(t *testing.T) {
	root := t.TempDir()
	s := &GenerationStore{Root: root}
	entry := append(field(1, []byte("RU")), field(2, field(1, []byte{127}))...)
	data := field(1, entry)
	generation, err := s.Publish(data, data, func(string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	status := InspectStore(root)
	if !status.Present || !status.Ready || status.Current != generation {
		t.Fatalf("ready status: %+v", status)
	}
	if err := s.writeTransaction(generation, "stopped"); err != nil {
		t.Fatal(err)
	}
	status = InspectStore(root)
	if !status.Pending || status.Ready || status.Phase != "stopped" {
		t.Fatalf("pending status: %+v", status)
	}
}
func TestInspectStoreRejectsUnsafeAndMissing(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	if status := InspectStore(root); status.Present || status.Ready {
		t.Fatalf("missing: %+v", status)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("generation-123", filepath.Join(root, ".current-next")); err != nil {
		t.Fatal(err)
	}
	if status := InspectStore(root); status.Error == "" || status.Ready {
		t.Fatalf("interrupted: %+v", status)
	}
}

func TestInspectStoreRejectsIncompleteAssetPair(t *testing.T) {
	for _, name := range []string{"geoip.dat", "geosite.dat"} {
		for _, mode := range []string{"missing", "empty", "symlink", "directory", "oversized"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				root := t.TempDir()
				s := &GenerationStore{Root: root}
				entry := append(field(1, []byte("RU")), field(2, field(1, []byte{127}))...)
				data := field(1, entry)
				gen, err := s.Publish(data, data, func(string) error { return nil })
				if err != nil {
					t.Fatal(err)
				}
				if st := InspectStore(root); !st.Ready {
					t.Fatalf("initial: %+v", st)
				}
				path := filepath.Join(root, gen, name)
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				switch mode {
				case "empty":
					err = os.WriteFile(path, nil, 0600)
				case "symlink":
					target := filepath.Join(root, "other.dat")
					if err := os.WriteFile(target, data, 0600); err != nil {
						t.Fatal(err)
					}
					err = os.Symlink(target, path)
				case "directory":
					err = os.Mkdir(path, 0700)
				case "oversized":
					f, openErr := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
					if openErr != nil {
						t.Fatal(openErr)
					}
					err = f.Truncate(int64(MaxBytes) + 1)
					if closeErr := f.Close(); closeErr != nil {
						t.Fatal(closeErr)
					}
				}
				if err != nil {
					t.Fatal(err)
				}
				st := InspectStore(root)
				if !st.Present || st.Ready || st.Pending || st.Current != gen || st.Error != "Missing or unsafe GeoData asset: "+name {
					t.Fatalf("incomplete asset pair: %+v", st)
				}
			})
		}
	}
}
