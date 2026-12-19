package ipc

import (
	"errors"
	"testing"
)

func TestDecidePipeServerTrust(t *testing.T) {
	denied := errors.New("Access is denied")
	cases := []struct {
		name  string
		facts pipeServerFacts
		want  bool
	}{
		{
			// The installed case Ilyasa hit: non-elevated tray cannot
			// open the Session 0 service process, but SCM PID matches.
			name:  "access denied but service pid matches",
			facts: pipeServerFacts{pid: 4242, servicePID: 4242, imageErr: denied},
			want:  true,
		},
		{
			name:  "access denied and pid mismatch refuses squatter",
			facts: pipeServerFacts{pid: 1111, servicePID: 4242, imageErr: denied},
			want:  false,
		},
		{
			name:  "access denied and no service refuses",
			facts: pipeServerFacts{pid: 1111, imageErr: denied},
			want:  false,
		},
		{
			name: "same executable headless engine",
			facts: pipeServerFacts{
				pid: 1111, image: `C:\dev\OpenPrintCast.exe`, self: `c:\dev\openprintcast.exe`,
			},
			want: true,
		},
		{
			name: "installed executable under Program Files",
			facts: pipeServerFacts{
				pid:         1111,
				image:       `C:\Program Files\OpenPrintCast\OpenPrintCast.exe`,
				self:        `C:\Users\me\Downloads\OpenPrintCast.exe`,
				programDirs: []string{`C:\Program Files`},
			},
			want: true,
		},
		{
			name: "lookalike executable elsewhere refuses",
			facts: pipeServerFacts{
				pid:         1111,
				image:       `C:\Users\me\OpenPrintCast.exe`,
				self:        `C:\Program Files\OpenPrintCast\OpenPrintCast.exe`,
				programDirs: []string{`C:\Program Files`},
			},
			want: false,
		},
		{
			name:  "runs as service account",
			facts: pipeServerFacts{pid: 1111, image: `D:\x\engine.exe`, runsAsService: true},
			want:  true,
		},
		{
			name:  "zero pids never match",
			facts: pipeServerFacts{imageErr: denied},
			want:  false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := decidePipeServerTrust(tc.facts)
			if got != tc.want {
				t.Fatalf("trust = %v, want %v (%s)", got, tc.want, reason)
			}
			if reason == "" {
				t.Fatal("empty reason")
			}
		})
	}
}
