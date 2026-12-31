package grandigiochinigiorno

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"
)

const (
	dayLayout              = "2006-01-02"
	maxStatisticsBodyBytes = 4096
)

var (
	statisticsGames = []string{"flagle", "parle"}
	guessKeys       = []string{"1", "2", "3", "4", "5", "6", "X"}
)

type gameStatistics struct {
	Guesses       map[string]int `json:"guesses"`
	CurrentStreak int            `json:"current_streak"`
	MaxStreak     int            `json:"max_streak"`
	LastPlayedDay string         `json:"last_played_day"`
}

// I totali vengono sostituiti solo da una partita di un giorno successivo e con
// un totale più alto: una seconda partita nello stesso giorno, o un dispositivo
// rimasto indietro, non sovrascrivono quelli salvati.
const upsertStatisticsQuery = `
INSERT INTO daily_game_statistics AS saved (game, guesses, current_streak, max_streak, last_played_day)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (game) DO UPDATE SET
	guesses = EXCLUDED.guesses,
	current_streak = EXCLUDED.current_streak,
	max_streak = EXCLUDED.max_streak,
	last_played_day = EXCLUDED.last_played_day
WHERE EXCLUDED.last_played_day > saved.last_played_day
	AND (SELECT sum(value::int) FROM jsonb_each_text(EXCLUDED.guesses))
		> (SELECT sum(value::int) FROM jsonb_each_text(saved.guesses))`

const selectStatisticsQuery = `
SELECT guesses, current_streak, max_streak, to_char(last_played_day, 'YYYY-MM-DD')
FROM daily_game_statistics
WHERE game = $1`

// HandleStatistics restituisce (GET) o aggiorna (PUT) i totali di un gioco. Il
// PUT risponde sempre con i totali salvati, anche quando scarta quelli ricevuti.
func (s GrandiGiochiniGiornoService) HandleStatistics(w http.ResponseWriter, r *http.Request) {
	authorized := s.isStatisticsRequestAuthorized(r)
	if !authorized {
		http.Error(w, "Non autorizzato", http.StatusUnauthorized)
		return
	}

	game := r.PathValue("game")
	knownGame := slices.Contains(statisticsGames, game)
	if !knownGame {
		http.Error(w, "Gioco sconosciuto", http.StatusNotFound)
		return
	}

	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		var statistics gameStatistics
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxStatisticsBodyBytes)).Decode(&statistics)
		if err != nil {
			http.Error(w, "JSON non valido", http.StatusBadRequest)
			return
		}

		err = statistics.validate()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		err = s.saveStatistics(r.Context(), game, statistics)
		if err != nil {
			log.Printf("Errore nel salvataggio delle statistiche di %s: %v", game, err)
			http.Error(w, "Errore nel salvataggio delle statistiche", http.StatusInternalServerError)
			return
		}
	default:
		http.Error(w, "Metodo non consentito", http.StatusMethodNotAllowed)
		return
	}

	saved, err := s.loadStatistics(r.Context(), game)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		log.Printf("Errore nella lettura delle statistiche di %s: %v", game, err)
		http.Error(w, "Errore nella lettura delle statistiche", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	err = json.NewEncoder(w).Encode(saved)
	if err != nil {
		log.Printf("Errore nella risposta delle statistiche: %v", err)
	}
}

// isStatisticsRequestAuthorized nega tutto se il token non è configurato.
func (s GrandiGiochiniGiornoService) isStatisticsRequestAuthorized(r *http.Request) bool {
	token := s.Config.GrandiGiochiniGiorno.StatisticsToken
	if token == "" {
		return false
	}

	received := r.Header.Get("Authorization")
	return subtle.ConstantTimeCompare([]byte(received), []byte("Bearer "+token)) == 1
}

func (g gameStatistics) validate() error {
	if len(g.Guesses) != len(guessKeys) {
		return errors.New("guesses deve contenere le chiavi da 1 a 6 e X")
	}
	for _, key := range guessKeys {
		count, exists := g.Guesses[key]
		if !exists || count < 0 {
			return fmt.Errorf("guesses[%s] mancante o negativo", key)
		}
	}

	if g.CurrentStreak < 0 || g.MaxStreak < g.CurrentStreak {
		return errors.New("serie non valida")
	}

	day, err := time.Parse(dayLayout, g.LastPlayedDay)
	if err != nil {
		return errors.New("last_played_day non valido")
	}

	// Un giorno nel futuro bloccherebbe tutti gli aggiornamenti successivi; le
	// 24 ore di margine coprono il fuso orario del dispositivo.
	latestDay := time.Now().UTC().Add(24 * time.Hour)
	inFuture := day.After(latestDay)
	if inFuture {
		return errors.New("last_played_day nel futuro")
	}

	return nil
}

func (s GrandiGiochiniGiornoService) saveStatistics(ctx context.Context, game string, statistics gameStatistics) error {
	guesses, err := json.Marshal(statistics.Guesses)
	if err != nil {
		return err
	}

	_, err = s.DB.ExecContext(ctx, upsertStatisticsQuery,
		game, string(guesses), statistics.CurrentStreak, statistics.MaxStreak, statistics.LastPlayedDay)
	return err
}

func (s GrandiGiochiniGiornoService) loadStatistics(ctx context.Context, game string) (gameStatistics, error) {
	var statistics gameStatistics
	var guesses []byte

	err := s.DB.QueryRowContext(ctx, selectStatisticsQuery, game).
		Scan(&guesses, &statistics.CurrentStreak, &statistics.MaxStreak, &statistics.LastPlayedDay)
	if err != nil {
		return gameStatistics{}, err
	}

	err = json.Unmarshal(guesses, &statistics.Guesses)
	return statistics, err
}
