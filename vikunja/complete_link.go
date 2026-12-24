package vikunja

import (
	"fmt"
	"net/http"
	"time"
)

const (
	apiPublicURL      = "https://api.scainimatteo.dev"
	completeLinkTitle = "✅ Segna come completato"
	timezoneName      = "Europe/Rome"
	dateTimeLayout    = "02/01/2006 15:04"
)

// completeLinkDue è la scadenza messa nel link della notifica (0 se il task non ha scadenza).
// Legare il link alla scadenza evita che un secondo click completi anche la ripetizione successiva.
func completeLinkDue(task *Task) int64 {
	noDueDate := task.DueDate.IsZero()
	if noDueDate {
		return 0
	}

	return task.DueDate.Unix()
}

// completeLink restituisce il link che completa il task. Senza il parametro due
// (es. aperto a mano dal browser) l'endpoint completa il task senza controllare la scadenza.
func completeLink(task *Task) string {
	return fmt.Sprintf("%s/vikunja/complete_task/%d?due=%d", apiPublicURL, task.ID, completeLinkDue(task))
}

func localTimezone() *time.Location {
	timezone, err := time.LoadLocation(timezoneName)
	if err != nil {
		return time.Local
	}

	return timezone
}

func formatDateTime(t time.Time) string {
	return t.In(localTimezone()).Format(dateTimeLayout)
}

// nextDueText descrive la prossima scadenza dei task che si ripetono, "" per gli altri.
func nextDueText(task *Task) string {
	repeating := task.IsRepeating()
	noDueDate := task.DueDate.IsZero()
	if !repeating || noDueDate {
		return ""
	}

	return ". Prossima scadenza: " + formatDateTime(task.DueDate)
}

func writeText(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	w.Write([]byte(text))
}
