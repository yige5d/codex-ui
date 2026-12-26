package codexpolicy

import "testing"

func TestEncodeParseDecode(t *testing.T) {
	tok := Encode(ApprovalOnRequest, SandboxWorkspace)
	if tok != "codex:on-request:workspace-write" {
		t.Fatalf("Encode = %q", tok)
	}
	a, s, ok := Parse(tok)
	if !ok || a != ApprovalOnRequest || s != SandboxWorkspace {
		t.Fatalf("Parse = %q %q %v", a, s, ok)
	}
	for _, bad := range []string{"", "default", "codex:", "codex:bad:workspace-write", "codex:never:bad", "codex:never"} {
		if Valid(bad) {
			t.Fatalf("Valid(%q) = true", bad)
		}
	}
	cases := []struct {
		mode, approval, sandbox string
	}{
		{"default", ApprovalUntrusted, SandboxWorkspace},
		{"bypassPermissions", ApprovalNever, SandboxDangerFull},
		{"dontAsk", ApprovalNever, SandboxReadOnly},
		{"plan", ApprovalNever, SandboxReadOnly},
		{"readOnly", ApprovalNever, SandboxReadOnly},
		{"acceptEdits", ApprovalOnRequest, SandboxWorkspace},
		{"auto", ApprovalOnRequest, SandboxWorkspace},
		{"workspaceEdit", ApprovalOnRequest, SandboxWorkspace},
		{"codex:never:read-only", ApprovalNever, SandboxReadOnly},
	}
	for _, c := range cases {
		a, s := Decode(c.mode)
		if a != c.approval || s != c.sandbox {
			t.Fatalf("Decode(%q) = %s/%s, want %s/%s", c.mode, a, s, c.approval, c.sandbox)
		}
	}
}
