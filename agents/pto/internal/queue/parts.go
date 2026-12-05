package queue

import (
	"database/sql"
	"errors"
)

// Состояние частей обработки (inzh.job_parts): изоляция отказов — часть с
// исчерпанными попытками помечается failed, задание продолжается с
// частичным покрытием.

// PartState — (состояние, попытки) части; пустая строка, если записи нет.
func (q *Queue) PartState(db *sql.DB, job *Job, kind, partID string) (string, int, error) {
	var state string
	var attempts int
	err := db.QueryRow(`SELECT state,attempts FROM inzh.job_parts WHERE job_id=$1 AND kind=$2 AND part_id=$3`,
		job.ID, kind, partID).Scan(&state, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return state, attempts, err
}

// PartAttempt — фиксация неудачной попытки части; возвращает новый счётчик.
// maxAttempts → состояние failed (терминально).
func (q *Queue) PartAttempt(db *sql.DB, job *Job, kind, partID, errCode string, maxAttempts int) (int, error) {
	var attempts int
	err := db.QueryRow(`INSERT INTO inzh.job_parts(job_id,kind,part_id,state,attempts,error_code,updated_at)
		VALUES($1,$2,$3,'running',1,$4,now())
		ON CONFLICT(job_id,kind,part_id) DO UPDATE
		SET attempts=inzh.job_parts.attempts+1, error_code=$4, state='running', updated_at=now()
		RETURNING attempts`, job.ID, kind, partID, errCode).Scan(&attempts)
	if err != nil {
		return 0, err
	}
	if attempts >= maxAttempts {
		if _, err := db.Exec(`UPDATE inzh.job_parts SET state='failed',updated_at=now()
			WHERE job_id=$1 AND kind=$2 AND part_id=$3`, job.ID, kind, partID); err != nil {
			return attempts, err
		}
	}
	return attempts, nil
}

// PartDone — часть завершена успешно.
func (q *Queue) PartDone(db *sql.DB, job *Job, kind, partID string) error {
	_, err := db.Exec(`INSERT INTO inzh.job_parts(job_id,kind,part_id,state,attempts,updated_at)
		VALUES($1,$2,$3,'done',0,now())
		ON CONFLICT(job_id,kind,part_id) DO UPDATE SET state='done',error_code='',updated_at=now()`,
		job.ID, kind, partID)
	return err
}
