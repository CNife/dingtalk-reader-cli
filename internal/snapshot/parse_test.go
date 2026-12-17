package snapshot

import (
	"strings"
	"testing"
)

func TestInteractiveActionLinks(t *testing.T) {
	cases := []struct {
		name    string
		content map[string]any
		wantURL string
	}{
		{
			name: "single_url",
			content: map[string]any{
				"attachments": []any{map[string]any{
					"type": 1201,
					"extension": map[string]any{
						"markdown":   "## 待办\n处理审批",
						"single_url": "https://example.com/single",
					},
				}},
			},
			wantURL: "https://example.com/single",
		},
		{
			name: "btn_json action_url",
			content: map[string]any{
				"attachments": []any{map[string]any{
					"type": 1201,
					"extension": map[string]any{
						"markdown": "按钮操作",
						"btn_json": `{"action_url":"https://example.com/button"}`,
					},
				}},
			},
			wantURL: "https://example.com/button",
		},
		{
			name: "extension as JSON string",
			content: map[string]any{
				"attachments": []any{map[string]any{
					"type":      1201,
					"extension": `{"markdown":"字符串扩展","single_url":"https://example.com/nested"}`,
				}},
			},
			wantURL: "https://example.com/nested",
		},
		{
			name: "no action link",
			content: map[string]any{
				"attachments": []any{map[string]any{
					"type":      1201,
					"extension": map[string]any{"markdown": "纯正文"},
				}},
			},
			wantURL: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, card := contentText(1201, tc.content, map[string]any{}, "")
			if card != nil {
				t.Fatalf("card=%+v want nil", card)
			}
			if tc.wantURL == "" {
				if text != "纯正文" {
					t.Fatalf("text=%q", text)
				}
				return
			}
			if got := interactiveActionURL(tc.content); got != tc.wantURL {
				t.Fatalf("url=%q want %q", got, tc.wantURL)
			}
			if strings.Contains(text, tc.wantURL) {
				t.Fatalf("text=%q should not contain url=%q", text, tc.wantURL)
			}
		})
	}
}
