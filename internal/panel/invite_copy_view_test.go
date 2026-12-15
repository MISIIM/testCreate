package panel

import (
	"bytes"
	"strings"
	"testing"

	"github.com/misiim/omegaform/web"
)

func TestInvitationCopyViewRendersManualFallbackAndPerRowStatus(t *testing.T) {
	invites := []inviteRow{
		{ID: 1, Mobile: "09123456781", RoleText: "مدیر", Link: "https://example.test/join/secret1"},
		{ID: 2, Mobile: "09123456782", RoleText: "بیننده", Link: "https://example.test/join/secret2"},
	}
	for _, canManage := range []bool{true, false} {
		var b bytes.Buffer
		data := membersData{CanManage: canManage, Invites: invites}
		if err := web.NewRenderer().RenderLayout(&b, "panel", "members", web.Page{Path: "/app/members", CSRF: "token", Data: data}); err != nil {
			t.Fatal(err)
		}
		out := b.String()
		for _, want := range []string{
			`id="invite-copy-help">برای کپی دستی، لینک دعوت را انتخاب و کپی کنید.`,
			`readonly value="https://example.test/join/secret1" aria-label="لینک دعوت برای 09123456781" aria-describedby="invite-copy-help" data-invite-copy-source`,
			`readonly value="https://example.test/join/secret2" aria-label="لینک دعوت برای 09123456782" aria-describedby="invite-copy-help" data-invite-copy-source`,
			`aria-label="کپی لینک دعوت برای 09123456781" data-invite-copy hidden>کپی</button>`,
			`aria-label="کپی لینک دعوت برای 09123456782" data-invite-copy hidden>کپی</button>`,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("canManage=%t: missing %q", canManage, want)
			}
		}
		if strings.Count(out, `role="status" aria-live="polite" aria-atomic="true" data-invite-copy-status`) != len(invites) {
			t.Errorf("canManage=%t: expected one status per invitation", canManage)
		}
		if strings.Contains(out, `data-copy="`) {
			t.Error("invitation links should not be duplicated in copy-button attributes")
		}
		if got := strings.Contains(out, `action="/app/members/invites/1/revoke"`); got != canManage {
			t.Errorf("canManage=%t: revoke form present=%t", canManage, got)
		}
	}
}
