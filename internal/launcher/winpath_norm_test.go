package launcher

import (
	"strings"
	"testing"
)

func TestV051Batch3NormalizeWindowsVerbatimPath(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "standard drive path stripped safely",
			in:   `\\?\C:\Users\Alice\AppData\Local\DiveMakeup\models\qwen.gguf`,
			want: `C:\Users\Alice\AppData\Local\DiveMakeup\models\qwen.gguf`,
		},
		{
			name: "drive root stripped safely",
			in:   `\\?\D:\`,
			want: `D:\`,
		},
		{
			name: "UNC path stripped safely",
			in:   `\\?\UNC\fileserver\share\models\qwen.gguf`,
			want: `\\fileserver\share\models\qwen.gguf`,
		},
		{
			name: "regular path untouched",
			in:   `C:\Users\Alice\models\qwen.gguf`,
			want: `C:\Users\Alice\models\qwen.gguf`,
		},
		{
			name: "posix path untouched",
			in:   `/Users/alice/models/qwen.gguf`,
			want: `/Users/alice/models/qwen.gguf`,
		},
		{
			name: "device path untouched",
			in:   `\\.\pipe\divemakeup`,
			want: `\\.\pipe\divemakeup`,
		},
		{
			name: "volume GUID verbatim path untouched",
			in:   `\\?\Volume{12345678-1234-1234-1234-1234567890ab}\models\qwen.gguf`,
			want: `\\?\Volume{12345678-1234-1234-1234-1234567890ab}\models\qwen.gguf`,
		},
		{
			name: "long path exceeding 259 UTF-16 preserved verbatim",
			in:   `\\?\C:\` + strings.Repeat("verylongdirectorysegment_", 12) + `model.gguf`,
			want: `\\?\C:\` + strings.Repeat("verylongdirectorysegment_", 12) + `model.gguf`,
		},
		{
			name: "dotdot segment preserved verbatim",
			in:   `\\?\C:\Users\..\Secret\model.gguf`,
			want: `\\?\C:\Users\..\Secret\model.gguf`,
		},
		{
			name: "trailing space segment preserved verbatim",
			in:   `\\?\C:\Users\folder \model.gguf`,
			want: `\\?\C:\Users\folder \model.gguf`,
		},
		{
			name: "trailing dot segment preserved verbatim",
			in:   `\\?\C:\Users\folder.\model.gguf`,
			want: `\\?\C:\Users\folder.\model.gguf`,
		},
		{
			name: "reserved DOS device name preserved verbatim",
			in:   `\\?\C:\Users\CON.txt`,
			want: `\\?\C:\Users\CON.txt`,
		},
		{
			name: "forward slash preserved verbatim",
			in:   `\\?\C:\Users/Alice\model.gguf`,
			want: `\\?\C:\Users/Alice\model.gguf`,
		},
		{
			name: "double interior backslash preserved verbatim",
			in:   `\\?\C:\Users\\Alice\model.gguf`,
			want: `\\?\C:\Users\\Alice\model.gguf`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeWindowsVerbatimPathForLegacyConsumer(tc.in)
			if got != tc.want {
				t.Fatalf("NormalizeWindowsVerbatimPathForLegacyConsumer(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
