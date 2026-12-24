package vikunja

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"api.scainimatteo.dev/services"
)

type VikunjaService struct {
	Config   services.Config
	Pushover *services.PushoverService
	Calendar *services.CalendarService
	DB       *sql.DB
}

func (s VikunjaService) HandleReminderWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Metodo non consentito", http.StatusMethodNotAllowed)
		return
	}

	var data VikunjaWebhookResponse
	err := json.NewDecoder(r.Body).Decode(&data)
	if err != nil {
		http.Error(w, "Errore JSON", http.StatusBadRequest)
		return
	}

	task, err := s.GetTaskByID(data.Data.Task.ID)
	if err != nil {
		http.Error(w, "Errore ottenimento task", http.StatusInternalServerError)
		return
	}

	s.HandleReminder(task, data.Data.Project.Title)

	for _, label := range task.Labels {
		switch label.Title {
		case "Autocomplete":
			err := s.completeTask(task)
			if err != nil {
				log.Printf("errore completamento task: %v", err)
			}
		}
	}

	w.WriteHeader(http.StatusOK)
}

func (s VikunjaService) HandleCreateTaskWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Metodo non consentito", http.StatusMethodNotAllowed)
		return
	}

	var data VikunjaWebhookResponse
	err := json.NewDecoder(r.Body).Decode(&data)
	if err != nil {
		http.Error(w, "Errore JSON", http.StatusBadRequest)
		return
	}

	task, err := s.GetTaskByID(data.Data.Task.ID)
	if err != nil {
		http.Error(w, "Errore ottenimento task", http.StatusInternalServerError)
		return
	}

	for _, label := range task.Labels {
		switch label.Title {
		case "Calendar":
			s.HandleCalendar(task)
		}
	}

	err = s.ensureDueDateReminder(task)
	if err != nil {
		log.Printf("errore aggiunta promemoria alla scadenza: %v", err)
	}
}

func (s VikunjaService) HandleUpdateTaskWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Metodo non consentito", http.StatusMethodNotAllowed)
		return
	}

	var data VikunjaWebhookResponse
	err := json.NewDecoder(r.Body).Decode(&data)
	if err != nil {
		http.Error(w, "Errore JSON: "+err.Error(), http.StatusBadRequest)
		return
	}

	task, err := s.GetTaskByID(data.Data.Task.ID)
	if err != nil {
		http.Error(w, "Errore ottenimento task", http.StatusInternalServerError)
		return
	}

	for _, label := range task.Labels {
		switch label.Title {
		case "Fix hours":
			err := s.fixHours(task)
			if err != nil {
				log.Printf("errore fix hours: %v", err)
			}
		}
	}

	err = s.ensureDueDateReminder(task)
	if err != nil {
		log.Printf("errore aggiunta promemoria alla scadenza: %v", err)
	}

	w.WriteHeader(http.StatusOK)
}

func (s VikunjaService) GetTaskByID(taskID int) (*Task, error) {
	url := fmt.Sprintf("%s/api/v1/tasks/%d", s.Config.Vikunja.BaseURL, taskID)

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("errore creazione richiesta: %v", err)
	}

	req.Header.Set("Authorization", "Bearer "+s.Config.Vikunja.APIToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("errore durante la chiamata API: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vikunja API ha risposto con status: %d", resp.StatusCode)
	}

	var task Task
	if err := json.NewDecoder(resp.Body).Decode(&task); err != nil {
		return nil, fmt.Errorf("errore decodifica risposta: %v", err)
	}

	return &task, nil
}

func (s VikunjaService) ValidateWebhookSignature(signatureHeader string, rawBody []byte, secret string) (bool, error) {
	return true, nil
}

func (s VikunjaService) HandleCalendar(task *Task) error {
	var googleEventID string

	err := s.DB.QueryRow("SELECT calendar_id FROM calendar_event WHERE vikunja_id = $1", task.ID).Scan(&googleEventID)

	switch err {
	case sql.ErrNoRows:
		{
			newEventID, err := s.Calendar.UpsertEvent(context.Background(), s.Config.Vikunja.CalendarID, "", task.Title, task.Description, task.DueDate)
			if err != nil {
				return err
			}

			_, err = s.DB.Exec("INSERT INTO calendar_event (vikunja_id, calendar_id) VALUES ($1, $2)", task.ID, newEventID)
			if err != nil {
				return err
			}
		}
	case nil:
		{
			_, err := s.Calendar.UpsertEvent(context.Background(), s.Config.Vikunja.CalendarID, googleEventID, task.Title, task.Description, task.DueDate)
			if err != nil {
				return err
			}
		}
	default:
		{
			return err
		}
	}

	return nil
}

func (s VikunjaService) HandleReminder(task *Task, projectTitle string) {
	if projectTitle == "" {
		projectTitle = "Reminder"
	}
	taskTitle := task.Title
	parentTitle := task.ParentTitle()
	if parentTitle != "" {
		taskTitle = parentTitle + " - " + task.Title
	}
	title := projectTitle + " - " + taskTitle

	message := fmt.Sprintf("https://vikunja.scainimatteo.dev/tasks/%d", task.ID)
	description := htmlToText(task.Description)
	if description != "" {
		message = description + "\n\n" + message
	}

	// Il link per completare il task va nel supplementary URL di Pushover, sotto il messaggio
	link := completeLink(task)
	s.Pushover.SendWithURL(title, message, s.Config.VikunjaPushoverToken, link, completeLinkTitle)
}

func htmlToText(content string) string {
	lineBreaks := regexp.MustCompile(`(?i)<br\s*/?>|</(p|div|li|h[1-6])>`)
	tags := regexp.MustCompile(`<[^>]*>`)
	emptyLines := regexp.MustCompile(`\n{3,}`)

	text := lineBreaks.ReplaceAllString(content, "\n")
	text = tags.ReplaceAllString(text, "")
	text = html.UnescapeString(text)
	text = emptyLines.ReplaceAllString(text, "\n\n")

	return strings.TrimSpace(text)
}

func (s VikunjaService) CompleteTask(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Metodo non consentito", http.StatusMethodNotAllowed)
		return
	}

	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Errore conversione ID", http.StatusBadRequest)
		return
	}

	// due è facoltativo: c'è nei link delle notifiche, manca quando l'endpoint si apre a mano dal browser
	dueParam := r.URL.Query().Get("due")
	checkDue := dueParam != ""
	due, err := strconv.ParseInt(dueParam, 10, 64)
	if checkDue && err != nil {
		http.Error(w, "Parametro due non valido", http.StatusBadRequest)
		return
	}

	task, err := s.GetTaskByID(id)
	if err != nil {
		http.Error(w, "Errore ottenimento task", http.StatusInternalServerError)
		return
	}

	// Con due il link vale solo per la scadenza per cui è stato inviato: se la scadenza
	// è cambiata (ripetizione già completata) un secondo click non completa la successiva
	currentDue := completeLinkDue(task)
	dueChanged := checkDue && currentDue != due
	if task.Done || dueChanged {
		writeText(w, http.StatusOK, "Task "+task.Title+" già completato o con scadenza cambiata"+nextDueText(task))
		return
	}

	err = s.completeTask(task)
	if err != nil {
		http.Error(w, "Errore completamento task", http.StatusInternalServerError)
		return
	}

	updatedTask, err := s.GetTaskByID(id)
	if err != nil {
		http.Error(w, "Errore ottenimento task", http.StatusInternalServerError)
		return
	}

	writeText(w, http.StatusOK, "Task "+updatedTask.Title+" completato"+nextDueText(updatedTask))
}

func (s VikunjaService) completeTask(task *Task) error {
	task.Done = true

	resp, err := s.callVikunjaAPI(task)
	if err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("vikunja API ha risposto con status %d", resp.StatusCode)
	}

	return nil
}

func (s VikunjaService) fixHours(task *Task) error {
	baseDate := task.DueDate
	if baseDate.IsZero() {
		baseDate = time.Now()
	}

	re := regexp.MustCompile(`Hour:\s*([0-9]{2})[:.]([0-9]{2})`)

	matches := re.FindStringSubmatch(task.Description)
	if len(matches) < 2 {
		return fmt.Errorf("formato orario non trovato all'inizio della stringa")
	}

	correctHours, _ := strconv.Atoi(matches[1])
	correctMinutes, _ := strconv.Atoi(matches[2])
	timezone, _ := time.LoadLocation("Europe/Rome")
	newDueDate := time.Date(baseDate.Year(), baseDate.Month(), baseDate.Day(), correctHours, correctMinutes, 0, 0, timezone)

	task.DueDate = newDueDate

	resp, err := s.callVikunjaAPI(task)

	if err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("vikunja API ha risposto con status %d", resp.StatusCode)
	}

	return nil
}

func (s VikunjaService) callVikunjaAPI(task *Task) (*http.Response, error) {
	url := fmt.Sprintf("%s/api/v1/tasks/%d", s.Config.Vikunja.BaseURL, task.ID)

	jsonPayload, err := json.Marshal(task)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonPayload))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Authorization", "Bearer "+s.Config.Vikunja.APIToken)
	req.Header.Set("Content-Type", "application/json")

	return http.DefaultClient.Do(req)
}
