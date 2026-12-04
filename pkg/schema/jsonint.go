package schema

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// JSONInt is an integer that also decodes a JSON string. The web forms are
// serialized with jQuery's serializeArray, which turns every control into a
// string, so a browser posts "vlan": "100" while curl and startctl post
// "vlan": 100. Both are accepted; responses still encode a plain number.
type JSONInt int

func (i *JSONInt) UnmarshalJSON(data []byte) error {
	text := strings.TrimSpace(string(data))
	if text == "" || text == "null" {
		*i = 0
		return nil
	}
	if text[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		text = strings.TrimSpace(s)
	}
	if text == "" {
		*i = 0
		return nil
	}
	v, err := strconv.Atoi(text)
	if err != nil {
		return fmt.Errorf("expected an integer, got %q", text)
	}
	*i = JSONInt(v)
	return nil
}
