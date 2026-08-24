package browser

import (
	"encoding/json"
	"fmt"
)

// parseStateJSON 解析 evaluate 返回的内层 JSON 字符串（JS 的 JSON.stringify 产物）。
func parseStateJSON(s string, out *PageState) error {
	if err := json.Unmarshal([]byte(s), out); err != nil {
		return fmt.Errorf("parse page state %q: %w", truncate(s, 200), err)
	}
	return nil
}
