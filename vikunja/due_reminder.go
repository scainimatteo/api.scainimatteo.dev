package vikunja

import (
	"fmt"
	"log"
	"net/http"
)

const (
	reminderRelativeToDueDate = "due_date"
	labelAutocomplete         = "Autocomplete"
)

func hasLabel(task *Task, title string) bool {
	for _, label := range task.Labels {
		if label.Title == title {
			return true
		}
	}

	return false
}

// hasDueDateReminder indica se il task ha già un promemoria all'ora di scadenza,
// relativo ("0 minuti prima della scadenza") o assoluto alla stessa ora.
func hasDueDateReminder(task *Task) bool {
	for _, reminder := range task.Reminders {
		atDueDate := reminder.RelativeTo == reminderRelativeToDueDate && reminder.RelativePeriod == 0
		sameTime := reminder.Reminder.Equal(task.DueDate)
		if atDueDate || sameTime {
			return true
		}
	}

	return false
}

// ensureDueDateReminder aggiunge un promemoria relativo alla scadenza (0 minuti prima) ai task aperti
// con una scadenza che non ce l'hanno già. Essendo relativo segue la scadenza quando cambia o si ripete.
// I task con l'etichetta Autocomplete restano come sono: il loro promemoria li completa.
func (s VikunjaService) ensureDueDateReminder(task *Task) error {
	noDueDate := task.DueDate.IsZero()
	autocomplete := hasLabel(task, labelAutocomplete)
	alreadyPresent := hasDueDateReminder(task)
	if task.Done || noDueDate || autocomplete || alreadyPresent {
		return nil
	}

	task.Reminders = append(task.Reminders, &Reminder{RelativeTo: reminderRelativeToDueDate, RelativePeriod: 0})

	resp, err := s.callVikunjaAPI(task)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("vikunja API ha risposto con status %d", resp.StatusCode)
	}

	log.Printf("promemoria alla scadenza aggiunto al task %d", task.ID)

	return nil
}
