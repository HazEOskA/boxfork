package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode"
	"unicode/utf8"
)

// OneName refuses a JSON object that names one field more than one time,
// in the same case or in another. encoding/json matches the name of a
// field in any case and keeps the last value, so the daemon reads such a
// body one way. A reader that keeps the names apart, as a map does, reads
// it another way, and writes it out again in another order. The control
// service is such a reader: with this check in the daemon and in the
// control service, a body means the same to the two, and a body that the
// two could read differently gets the same answer from both.
//
// Only the names at the top of the object are checked: the control service
// passes each value on as it got it. A body that is not an object is left
// to the decoder, which says what is wrong with it.
func OneName(body []byte) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	seen := map[string]string{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil
		}
		name, _ := tok.(string)
		folded := foldName(name)
		if first, ok := seen[folded]; ok {
			return fmt.Errorf("the body has the field %s more than one time: as %q and as %q. Give each field one time", first, first, name)
		}
		seen[folded] = name
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil
		}
	}
	return nil
}

// foldName folds a name as encoding/json does when it matches a name to a
// field: two names fold the same exactly when bytes.EqualFold says they
// are equal, so "ſ" (the long s) folds as "s" and the Kelvin sign as "k".
func foldName(name string) string {
	out := make([]byte, 0, len(name))
	for _, r := range name {
		if r < utf8.RuneSelf {
			if 'a' <= r && r <= 'z' {
				r -= 'a' - 'A'
			}
			out = append(out, byte(r))
			continue
		}
		out = utf8.AppendRune(out, unicode.ToUpper(unicode.ToLower(r)))
	}
	return string(out)
}
