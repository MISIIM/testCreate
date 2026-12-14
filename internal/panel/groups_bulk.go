package panel

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/misiim/omegaform/internal/auth"
)

type groupBulkPerson struct {
	groupPerson
	InputName, InputMobile string
}

type groupBulkPage struct {
	Group                                      int64
	GroupName, Operation, Error                string
	ReturnURL, ReturnQ, ReturnSort, ReturnPage string
	People                                     []groupBulkPerson
}

// BulkGroupPeople reviews selected members before editing or removing them.
// All writes share the tenant lock and a single transaction with roster sync.
func (a *App) BulkGroupPeople(w http.ResponseWriter, r *http.Request) {
	u := a.participantPageAccess(w, r)
	if u == nil {
		return
	}
	gid, err := groupID(r)
	if err != nil {
		a.groupRedirect(w, r, gid, err)
		return
	}
	if err = r.ParseForm(); err != nil {
		a.groupRedirect(w, r, gid, groupError("درخواست نامعتبر است"))
		return
	}
	raw := r.PostForm["person"]
	if len(raw) == 0 || len(raw) > 15 {
		a.groupRedirect(w, r, gid, groupError("بین یک تا ۱۵ نفر از همین صفحه انتخاب کنید"))
		return
	}
	ids := make([]int64, 0, len(raw))
	seen := map[int64]bool{}
	for _, value := range raw {
		id, e := strconv.ParseInt(value, 10, 64)
		if e != nil || id <= 0 || seen[id] {
			a.groupRedirect(w, r, gid, groupError("انتخاب اعضا نامعتبر است"))
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	op := r.FormValue("operation")
	if op != "edit" && op != "remove" {
		a.groupRedirect(w, r, gid, groupError("عملیات نامعتبر است"))
		return
	}
	d := groupBulkPage{Group: gid, Operation: op, ReturnURL: groupReturnLocation(gid, r), ReturnQ: r.FormValue("return_q"), ReturnSort: r.FormValue("return_sort"), ReturnPage: r.FormValue("return_page")}
	commit := r.FormValue("stage") == "commit"
	if commit && r.FormValue("confirm") != "on" {
		a.groupRedirect(w, r, gid, groupError("تأیید عملیات لازم است"))
		return
	}
	err = a.groupTx(r.Context(), u, func(ctx context.Context, tx *sql.Tx) error {
		if e := tx.QueryRowContext(ctx, `SELECT name FROM participant_groups WHERE tenant_id=$1 AND id=$2`, u.TenantID, gid).Scan(&d.GroupName); e != nil {
			return e
		}
		for _, id := range ids {
			p := groupBulkPerson{groupPerson: groupPerson{ID: id}}
			if e := tx.QueryRowContext(ctx, `SELECT p.full_name,p.mobile,COALESCE(p.identifier,'') FROM participant_profiles p JOIN participant_group_members m ON m.tenant_id=p.tenant_id AND m.participant_id=p.id WHERE p.tenant_id=$1 AND m.group_id=$2 AND p.id=$3`, u.TenantID, gid, id).Scan(&p.Name, &p.Mobile, &p.Identifier); e != nil {
				return e
			}
			rows, e := tx.QueryContext(ctx, `SELECT g.id,g.name FROM participant_group_members m JOIN participant_groups g ON g.id=m.group_id AND g.tenant_id=m.tenant_id WHERE m.tenant_id=$1 AND m.participant_id=$2 ORDER BY g.id`, u.TenantID, id)
			if e != nil {
				return e
			}
			for rows.Next() {
				var g int64
				var n string
				if e = rows.Scan(&g, &n); e != nil {
					rows.Close()
					return e
				}
				p.GroupsVersion += fmt.Sprintf("%d,", g)
				p.GroupNames = append(p.GroupNames, n)
			}
			e = rows.Err()
			rows.Close()
			if e != nil {
				return e
			}
			if commit {
				key := strconv.FormatInt(id, 10)
				if p.Name != r.FormValue("old_name_"+key) || p.Mobile != r.FormValue("old_mobile_"+key) || p.GroupsVersion != r.FormValue("groups_version_"+key) {
					return groupError("اطلاعات یا گروه‌های یکی از اعضا تغییر کرده است؛ دوباره انتخاب و بررسی کنید")
				}
			}
			p.InputName, p.InputMobile = p.Name, p.Mobile
			if commit && op == "edit" {
				key := strconv.FormatInt(id, 10)
				p.InputName = strings.TrimSpace(r.FormValue("name_" + key))
				p.InputMobile = r.FormValue("mobile_" + key)
			}
			d.People = append(d.People, p)
		}
		if !commit {
			return nil
		}
		if op == "edit" {
			for _, p := range d.People {
				if len([]rune(p.InputName)) < 2 || len([]rune(p.InputName)) > 100 || !auth.ValidMobile(auth.NormalizeMobile(p.InputMobile)) {
					return groupError("نام یا موبایل یکی از اعضا معتبر نیست")
				}
			}
			for _, p := range d.People {
				if p.InputName == p.Name && auth.NormalizeMobile(p.InputMobile) == p.Mobile {
					continue
				}
				if e := editGroupPerson(ctx, tx, u.TenantID, gid, p.ID, p.InputName, auth.NormalizeMobile(p.InputMobile)); e != nil {
					return e
				}
			}
			return nil
		}
		for _, id := range ids {
			res, e := tx.ExecContext(ctx, `DELETE FROM participant_group_members WHERE tenant_id=$1 AND group_id=$2 AND participant_id=$3`, u.TenantID, gid, id)
			if e != nil {
				return e
			}
			n, e := res.RowsAffected()
			if e != nil {
				return e
			}
			if n != 1 {
				return sql.ErrNoRows
			}
		}
		return syncGroupUpcoming(ctx, tx, u.TenantID, gid)
	})
	if err != nil {
		if commit && op == "edit" && len(d.People) == len(ids) {
			d.Error = groupPublicError(err)
			a.render(w, r, "panel", "group_bulk", "بررسی اعضای انتخاب‌شده — OmegaForm", "بررسی عملیات گروهی", d)
			return
		}
		a.groupRedirect(w, r, gid, err)
		return
	}
	if commit {
		a.groupRedirect(w, r, gid, nil)
		return
	}
	a.render(w, r, "panel", "group_bulk", "بررسی اعضای انتخاب‌شده — OmegaForm", "بررسی عملیات گروهی", d)
}
