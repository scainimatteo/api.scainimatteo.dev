package services

import (
	"database/sql"
	"fmt"
	"log"
	"time"

	_ "github.com/lib/pq"
)

const (
	databaseStartupTimeout = 2 * time.Minute
	databaseRetryInterval  = 2 * time.Second
)

func NewDatabaseConnection(host, port, user, password, dbname string) (*sql.DB, error) {
	connStr := fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		host, port, user, password, dbname)

	db, err := sql.Open("postgres", connStr)
	if err != nil {
		return nil, fmt.Errorf("errore in sql.Open: %v", err)
	}

	err = waitForDatabase(db)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("errore nel ping del database: %v", err)
	}

	log.Println("Connessione Postgres riuscita (via lib/pq)!")
	return db, nil

}

// waitForDatabase riprova il ping finché il database non risponde: all'avvio del
// Pi il container di Postgres può partire qualche secondo dopo questo servizio.
func waitForDatabase(db *sql.DB) error {
	deadline := time.Now().Add(databaseStartupTimeout)

	for {
		err := db.Ping()
		if err != nil {
			now := time.Now()
			expired := now.After(deadline)
			if expired {
				return err
			}

			log.Printf("Database non ancora raggiungibile, nuovo tentativo tra %s: %v", databaseRetryInterval, err)
			time.Sleep(databaseRetryInterval)
			continue
		}

		return nil
	}
}
