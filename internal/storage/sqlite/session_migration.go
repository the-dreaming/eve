package sqlite

import (
	"database/sql"
	"fmt"
)

func migrateSessionIdentity(database *sql.DB) error {
	transaction, err := database.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	var migrated bool
	err = transaction.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('digested_sessions') WHERE name='provider')`).Scan(&migrated)
	if err != nil {
		return err
	}
	if !migrated {
		if _, err := transaction.Exec(sessionIdentityMigration); err != nil {
			return fmt.Errorf("migrate session identities: %w", err)
		}
	}
	_, err = transaction.Exec(`CREATE INDEX IF NOT EXISTS digested_sessions_native ON digested_sessions(session_id,provider);
CREATE INDEX IF NOT EXISTS digested_conversations_scope ON digested_conversations(provider,session_id);
CREATE INDEX IF NOT EXISTS recall_events_scope ON recall_events(session_id,source);`)
	if err != nil {
		return err
	}
	return transaction.Commit()
}

// History can contain several providers for one ID. Keep each provider's source versions and
// retain unattributable data under the empty provider instead of assigning it to a client.
const sessionIdentityMigration = `
ALTER TABLE digested_sessions RENAME TO unscoped_sessions;
ALTER TABLE digested_conversations RENAME TO unscoped_conversations;
` + sessionTables + `
WITH conversation_providers AS (
 SELECT DISTINCT old.conversation_id, old.session_id, COALESCE(s.provider,'') AS provider
 FROM unscoped_conversations old
 LEFT JOIN knowledge_sources s ON s.kind='session' AND s.source_key=old.conversation_id
)
INSERT INTO digested_conversations(provider,conversation_id,session_id,transcript_hash,source_id)
SELECT cp.provider,cp.conversation_id,cp.session_id,
 CASE WHEN current.id IS NOT NULL OR
   (SELECT COUNT(*) FROM conversation_providers p WHERE p.conversation_id=cp.conversation_id)=1
 THEN old.transcript_hash ELSE '' END,
 COALESCE(current.id,'')
FROM conversation_providers cp
JOIN unscoped_conversations old ON old.conversation_id=cp.conversation_id
LEFT JOIN knowledge_sources current ON current.id=old.source_id AND current.kind='session'
 AND current.source_key=cp.conversation_id AND current.provider=cp.provider;

WITH attributed_sessions(session_id,provider) AS (
 SELECT session_id,provider FROM digested_conversations
 UNION
 SELECT s.source_key,s.provider FROM knowledge_sources s
 WHERE s.kind='session' AND NOT EXISTS (
   SELECT 1 FROM digested_conversations c WHERE c.provider=s.provider AND c.conversation_id=s.source_key
 )
 UNION
 SELECT json_extract(metadata,'$.session_id'), COALESCE(json_extract(metadata,'$.agent_source'),'')
 FROM docs WHERE source='transcripts' AND origin_id=''
)
INSERT INTO digested_sessions(provider,session_id,transcript_hash,created_at)
SELECT COALESCE(a.provider,''), old.session_id,
 CASE WHEN (SELECT COUNT(*) FROM attributed_sessions p WHERE p.session_id=old.session_id)<=1
 THEN old.transcript_hash ELSE COALESCE((
   SELECT c.transcript_hash FROM digested_conversations c
   WHERE c.session_id=old.session_id AND c.provider=a.provider AND c.transcript_hash=old.transcript_hash
   LIMIT 1
 ),(
   SELECT c.transcript_hash FROM digested_conversations c
   LEFT JOIN knowledge_sources s ON s.id=c.source_id
   WHERE c.session_id=old.session_id AND c.provider=a.provider AND c.transcript_hash<>''
   ORDER BY s.created_at DESC,c.conversation_id LIMIT 1
 ),'') END, old.created_at
FROM unscoped_sessions old LEFT JOIN attributed_sessions a ON a.session_id=old.session_id;
DROP TABLE unscoped_conversations;
DROP TABLE unscoped_sessions;
`
