package sqlite

import (
	"context"
	"database/sql"

	"eve/internal/knowledge"
)

const sessionSources = `SELECT s.id FROM knowledge_sources s WHERE s.kind='session' AND s.provider=ds.provider
 AND COALESCE((SELECT c.session_id FROM digested_conversations c
   WHERE c.provider=s.provider AND c.conversation_id=s.source_key),s.source_key)=ds.session_id`

const sessionDocuments = `d.origin_id IN (` + sessionSources + `)
 OR (d.source='transcripts' AND d.origin_id='' AND json_extract(d.metadata,'$.session_id')=ds.session_id
 AND COALESCE(json_extract(d.metadata,'$.agent_source'),'')=ds.provider)`

// The current source wins. Legacy rows without one fall back to source chronology.
const sessionProject = `COALESCE((SELECT project FROM (
 SELECT s.project, 0 AS priority, c.conversation_id AS conversation, s.created_at, s.id
 FROM digested_conversations c JOIN knowledge_sources s ON s.id=c.source_id AND s.kind='session'
 AND s.provider=c.provider AND s.source_key=c.conversation_id
 WHERE c.provider=ds.provider AND c.session_id=ds.session_id
 UNION ALL
 SELECT s.project, 1, '', s.created_at, s.id FROM knowledge_sources s WHERE s.id IN (` + sessionSources + `)
 ) ORDER BY priority,conversation,created_at DESC,id DESC LIMIT 1),'')`

const sessionSummaries = `SELECT ds.session_id,ds.transcript_hash,ds.created_at,ds.provider,` + sessionProject + `,
 (SELECT COUNT(*) FROM knowledge_sources WHERE id IN (` + sessionSources + `)),
 (SELECT COUNT(*) FROM docs d WHERE d.status='active' AND (` + sessionDocuments + `)),
 (SELECT COUNT(*) FROM docs d WHERE d.status='superseded' AND (` + sessionDocuments + `))
 FROM digested_sessions ds`

func (repository *Repository) Sessions(ctx context.Context) ([]knowledge.Session, error) {
	rows, err := repository.database.QueryContext(ctx, sessionSummaries+` ORDER BY ds.created_at DESC,ds.session_id,ds.provider`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sessions []knowledge.Session
	for rows.Next() {
		var session knowledge.Session
		err := rows.Scan(&session.ID, &session.TranscriptHash, &session.DigestedAt, &session.Provider, &session.Project,
			&session.SourceVersions, &session.ActiveRecords, &session.SupersededRecords)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

func resolveSession(ctx context.Context, transaction *sql.Tx, selection knowledge.SessionSelection) (knowledge.SessionKey, error) {
	query := `SELECT provider FROM digested_sessions WHERE session_id=?`
	args := []any{selection.ID}
	if selection.Provider != nil {
		query += ` AND provider=?`
		args = append(args, *selection.Provider)
	}
	rows, err := transaction.QueryContext(ctx, query, args...)
	if err != nil {
		return knowledge.SessionKey{}, err
	}
	defer rows.Close()
	key := knowledge.SessionKey{ID: selection.ID}
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return key, err
		}
		return key, knowledge.ErrNotFound
	}
	if err := rows.Scan(&key.Provider); err != nil {
		return key, err
	}
	if rows.Next() {
		return key, knowledge.ErrAmbiguousSession
	}
	return key, rows.Err()
}

func (repository *Repository) Session(ctx context.Context, selection knowledge.SessionSelection) (knowledge.Session, error) {
	var session knowledge.Session
	transaction, err := repository.database.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return session, err
	}
	defer transaction.Rollback()
	key, err := resolveSession(ctx, transaction, selection)
	if err != nil {
		return session, err
	}
	err = transaction.QueryRowContext(ctx, sessionSummaries+` WHERE ds.session_id=? AND ds.provider=?`, key.ID, key.Provider).Scan(
		&session.ID, &session.TranscriptHash, &session.DigestedAt, &session.Provider, &session.Project,
		&session.SourceVersions, &session.ActiveRecords, &session.SupersededRecords)
	if err != nil {
		return session, err
	}
	session.Sources, err = loadSessionSources(ctx, transaction, key)
	if err != nil {
		return session, err
	}
	session.Documents, err = loadSessionDocuments(ctx, transaction, key)
	if err != nil {
		return session, err
	}
	return session, transaction.Commit()
}

const selectedSession = `WITH ds(session_id,provider) AS (VALUES (?,?)) `

func loadSessionSources(ctx context.Context, transaction *sql.Tx, key knowledge.SessionKey) ([]knowledge.Source, error) {
	rows, err := transaction.QueryContext(ctx, selectedSession+`SELECT id,kind,source_key,provider,project,title,content,content_hash,created_at
 FROM knowledge_sources AS candidate WHERE EXISTS (SELECT 1 FROM ds WHERE candidate.id IN (`+sessionSources+`)) ORDER BY created_at,id`, key.ID, key.Provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sources []knowledge.Source
	for rows.Next() {
		var source knowledge.Source
		if err := rows.Scan(&source.ID, &source.Kind, &source.Key, &source.Provider, &source.Project, &source.Title, &source.Content, &source.ContentHash, &source.CreatedAt); err != nil {
			return nil, err
		}
		sources = append(sources, source)
	}
	return sources, rows.Err()
}

func loadSessionDocuments(ctx context.Context, transaction *sql.Tx, key knowledge.SessionKey) ([]knowledge.Document, error) {
	rows, err := transaction.QueryContext(ctx, selectedSession+`SELECT source,source_id,ts,title,content,metadata,kind,area,scope,project,embedding,
 status,superseded_by,superseded_at,consolidation_reason,origin_id FROM docs d CROSS JOIN ds
 WHERE `+sessionDocuments+` ORDER BY d.id`, key.ID, key.Provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var documents []knowledge.Document
	for rows.Next() {
		document, err := scanDocument(rows)
		if err != nil {
			return nil, err
		}
		documents = append(documents, document)
	}
	return documents, rows.Err()
}

func (repository *Repository) ForgetSession(ctx context.Context, selection knowledge.SessionSelection) (knowledge.ForgetResult, error) {
	var result knowledge.ForgetResult
	transaction, err := repository.database.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer transaction.Rollback()
	key, err := resolveSession(ctx, transaction, selection)
	if err != nil {
		return result, err
	}
	result = knowledge.ForgetResult{SessionID: key.ID, Provider: key.Provider}
	if err := forgetSessionKnowledge(ctx, transaction, key, &result); err != nil {
		return result, err
	}
	if err := forgetSessionHistory(ctx, transaction, key, &result); err != nil {
		return result, err
	}
	return result, transaction.Commit()
}

func forgetSessionKnowledge(ctx context.Context, transaction *sql.Tx, key knowledge.SessionKey, result *knowledge.ForgetResult) error {
	const matchingDocuments = `SELECT d.id,d.source_id FROM docs d CROSS JOIN ds WHERE ` + sessionDocuments
	var err error
	result.ReactivatedRecords, err = affectedRows(ctx, transaction, selectedSession+`, matching AS (`+matchingDocuments+`)
 UPDATE docs SET status='active',superseded_by='',superseded_at='',consolidation_reason=''
 WHERE status='superseded' AND superseded_by IN (SELECT source_id FROM matching) AND id NOT IN (SELECT id FROM matching)`, key.ID, key.Provider)
	if err != nil {
		return err
	}
	result.RemovedRecords, err = affectedRows(ctx, transaction, selectedSession+`DELETE FROM docs WHERE id IN (SELECT id FROM (`+matchingDocuments+`))`, key.ID, key.Provider)
	if err != nil {
		return err
	}
	result.RemovedSources, err = affectedRows(ctx, transaction, selectedSession+`DELETE FROM knowledge_sources AS candidate
 WHERE EXISTS (SELECT 1 FROM ds WHERE candidate.id IN (`+sessionSources+`))`, key.ID, key.Provider)
	return err
}

func forgetSessionHistory(ctx context.Context, transaction *sql.Tx, key knowledge.SessionKey, result *knowledge.ForgetResult) error {
	if _, err := transaction.ExecContext(ctx, `DELETE FROM recall_results WHERE recall_id IN (
 SELECT id FROM recall_events WHERE session_id=? AND source=?)`, key.ID, key.Provider); err != nil {
		return err
	}
	var err error
	result.RemovedRecalls, err = affectedRows(ctx, transaction, `DELETE FROM recall_events WHERE session_id=? AND source=?`, key.ID, key.Provider)
	if err != nil {
		return err
	}
	if _, err := transaction.ExecContext(ctx, `DELETE FROM digested_conversations WHERE session_id=? AND provider=?`, key.ID, key.Provider); err != nil {
		return err
	}
	_, err = transaction.ExecContext(ctx, `DELETE FROM digested_sessions WHERE session_id=? AND provider=?`, key.ID, key.Provider)
	return err
}

func affectedRows(ctx context.Context, transaction *sql.Tx, query string, args ...any) (int, error) {
	result, err := transaction.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	count, err := result.RowsAffected()
	return int(count), err
}
