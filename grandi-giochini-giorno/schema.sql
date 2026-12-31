-- Totali dei giochi giornalieri, una riga per gioco.
CREATE TABLE IF NOT EXISTS daily_game_statistics (
    game            TEXT PRIMARY KEY,
    guesses         JSONB NOT NULL, -- {"1": n, ..., "6": n, "X": n}, X = partite perse
    current_streak  INTEGER NOT NULL,
    max_streak      INTEGER NOT NULL,
    last_played_day DATE NOT NULL
);
