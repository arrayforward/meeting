package browser

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStripCodeFence(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "think block + normal action",
			in:   `<think>我要分析页面。{"action":"click","selector":"#a"}</think> {"action":"click","selector":"#join-btn","reason":"点击"}`,
			want: `{"action":"click","selector":"#join-btn","reason":"点击"}`,
		},
		{
			name: "evaluate with nested braces in script",
			in:   `{"action":"evaluate","script":"(()=>{const b=[...document.querySelectorAll('button,div')].find(x=>x.textContent.includes('连接'));if(b){b.click();return 'clicked'}return 'not found'})()","reason":"连接"}`,
			want: `{"action":"evaluate","script":"(()=>{const b=[...document.querySelectorAll('button,div')].find(x=>x.textContent.includes('连接'));if(b){b.click();return 'clicked'}return 'not found'})()","reason":"连接"}`,
		},
		{
			name: "code fence",
			in:   "```json\n{\"action\":\"wait\",\"ms\":1000}\n```",
			want: `{"action":"wait","ms":1000}`,
		},
		{
			name: "trailing text",
			in:   `{"action":"done"} 已加入`,
			want: `{"action":"done"}`,
		},
	}
	for _, c := range cases {
		got := stripCodeFence(c.in)
		var g, w any
		if err := json.Unmarshal([]byte(got), &g); err != nil {
			t.Errorf("%s: parse got failed: %v (got=%q)", c.name, err, got)
			continue
		}
		if err := json.Unmarshal([]byte(c.want), &w); err != nil {
			t.Errorf("%s: bad want", c.name)
			continue
		}
		if strings.TrimSpace(got) != strings.TrimSpace(c.want) {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}
