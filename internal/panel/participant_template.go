package panel

import (
	"io/fs"
	"net/http"

	"github.com/misiim/omegaform/web"
)

// ParticipantTemplate serves the checked-in sample workbook used by roster import.
func (a *App) ParticipantTemplate(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(web.Static(), "files/participants-template.xlsx")
	if err != nil {
		http.Error(w, "فایل نمونه پیدا نشد", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="participants-template.xlsx"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
