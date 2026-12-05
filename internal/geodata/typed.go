package geodata

import "google.golang.org/protobuf/encoding/protowire"

// ValidateTyped checks the format of every item, as well as category names.
// It does not materialize the entire expanded database.
func ValidateTyped(name string, data []byte) error {
	if _, err := Browse(name, data, "", 0, 1); err != nil {
		return err
	}
	return walkFields(data, func(n protowire.Number, t protowire.Type, b []byte) error {
		if n != 1 || t != protowire.BytesType {
			return nil
		}
		return walkFields(b, func(n protowire.Number, t protowire.Type, v []byte) error {
			if n != 2 || t != protowire.BytesType {
				return nil
			}
			_, err := browseItem(name, v)
			return err
		})
	})
}
