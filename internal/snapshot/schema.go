package snapshot

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

const SchemaVersion = "1"
const ProjectionVersion = "1"

const (
	MetaSchemaVersion     = "schema_version"
	MetaProjectionVersion = "projection_version"
	MetaUID               = "uid"
	MetaSourceFingerprint = "source_fingerprint"
	MetaSourceDir         = "source_dir"
	MetaSyncedAtMS        = "synced_at_ms"
	MetaLatestMessageMS   = "latest_message_ms"
)

var ErrLegacySnapshot = errors.New("旧格式快照缺少 meta.schema_version，请重新运行 dingtalk-reader sync")

var schemaStatements = []string{
	`CREATE TABLE meta (
		key TEXT PRIMARY KEY,
		value TEXT
	)`,
	`CREATE TABLE conversations (
		cid TEXT PRIMARY KEY,
		kind TEXT NOT NULL,
		type TEXT NOT NULL,
		title TEXT NOT NULL,
		member_count INTEGER,
		unread_count INTEGER,
		is_top INTEGER,
		top_order INTEGER,
		is_project INTEGER,
		is_bot INTEGER,
		is_archived INTEGER,
		is_notification INTEGER,
		owner_id INTEGER,
		other_uid TEXT,
		create_at INTEGER,
		last_modify INTEGER,
		search_text TEXT
	)`,
	`CREATE TABLE users (
		uid INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		real_name TEXT,
		nick TEXT,
		pinyin TEXT,
		alias TEXT,
		aliases_json TEXT,
		is_bot INTEGER,
		single_cid TEXT,
		search_text TEXT
	)`,
	`CREATE TABLE group_members (
		cid TEXT NOT NULL,
		uid INTEGER NOT NULL,
		group_nick TEXT,
		role TEXT,
		is_owner INTEGER,
		message_count INTEGER NOT NULL DEFAULT 0,
		last_message_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (cid, uid)
	)`,
	`CREATE TABLE messages (
		id INTEGER PRIMARY KEY,
		cid TEXT NOT NULL,
		mid INTEGER NOT NULL,
		sender_id INTEGER NOT NULL,
		sender_name TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		created_at_str TEXT NOT NULL,
		content_type INTEGER NOT NULL,
		content_type_name TEXT NOT NULL,
		content_kind TEXT NOT NULL,
		text TEXT NOT NULL,
		own_text TEXT NOT NULL,
		search_text TEXT NOT NULL,
		is_mine INTEGER NOT NULL,
		is_bot_sender INTEGER NOT NULL,
		is_bot_conv INTEGER NOT NULL,
		is_system INTEGER NOT NULL,
		is_recalled INTEGER NOT NULL,
		mentions_me INTEGER NOT NULL,
		mentions_all INTEGER NOT NULL,
		my_reaction INTEGER NOT NULL,
		quote_cid TEXT,
		quote_mid INTEGER,
		thread_parent_id TEXT,
		action_url TEXT,
		blurred_path TEXT,
		card_json TEXT,
		attachments_json TEXT,
		quote_json TEXT,
		reactions_json TEXT,
		media_json TEXT,
		contact_json TEXT,
		ding_json TEXT,
		at_ids_json TEXT,
		UNIQUE (cid, mid)
	)`,
	`CREATE TABLE message_mentions (
		cid TEXT NOT NULL,
		mid INTEGER NOT NULL,
		uid TEXT NOT NULL,
		name TEXT,
		PRIMARY KEY (cid, mid, uid)
	)`,
	`CREATE TABLE message_links (
		id INTEGER PRIMARY KEY,
		cid TEXT NOT NULL,
		mid INTEGER NOT NULL,
		created_at INTEGER NOT NULL,
		kind TEXT NOT NULL,
		title TEXT,
		url TEXT,
		filename TEXT
	)`,
	`CREATE INDEX idx_msg_conv_time ON messages(cid, created_at, mid)`,
	`CREATE INDEX idx_msg_time ON messages(created_at DESC, mid DESC)`,
	`CREATE INDEX idx_msg_quote ON messages(quote_cid, quote_mid)`,
	`CREATE INDEX idx_gm_uid ON group_members(uid)`,
}

func ReadMeta(path string) (map[string]string, error) {
	db, err := sqlitex.Open(path, "mode=ro&immutable=1")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT key, value FROM meta`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	meta := map[string]string{}
	for rows.Next() {
		var k, v sql.NullString
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		meta[k.String] = v.String
	}
	return meta, rows.Err()
}

func ValidateMeta(meta map[string]string) error {
	version := strings.TrimSpace(meta[MetaSchemaVersion])
	if version == "" {
		return ErrLegacySnapshot
	}
	if version != SchemaVersion {
		return fmt.Errorf("不支持的快照 schema_version %s（当前支持 %s），请重新运行 dingtalk-reader sync", version, SchemaVersion)
	}
	return nil
}
