-- 成员定向投递。时间统一存 UTC；历史不依赖原文件仍然存在。
CREATE TABLE IF NOT EXISTS es_delivery (
    delivery_id varchar(36) PRIMARY KEY,
    request_id varchar(64) NOT NULL,
    batch_id varchar(64) NOT NULL,
    sender_id bigint NOT NULL CHECK (sender_id > 0),
    recipient_id bigint NOT NULL CHECK (recipient_id > 0 AND recipient_id != sender_id),
    sender_name varchar(128) NOT NULL,
    recipient_name varchar(128) NOT NULL,
    file_id bigint NOT NULL,
    source_version bigint NOT NULL,
    space_type varchar(16) NOT NULL CHECK (space_type IN ('personal', 'shared')),
    owner_id bigint NOT NULL,
    content_path text NOT NULL,
    file_name varchar(512) NOT NULL,
    file_size bigint NOT NULL CHECK (file_size >= 0),
    content_md5 varchar(32) NOT NULL,
    state varchar(16) NOT NULL CHECK (state IN ('pending', 'downloaded', 'rejected', 'revoked')),
    created_at timestamp NOT NULL,
    notified_at timestamp,
    completed_at timestamp,
    UNIQUE(sender_id, request_id)
);
CREATE INDEX IF NOT EXISTS es_delivery_recipient_history ON es_delivery(recipient_id, created_at DESC, delivery_id DESC);
CREATE INDEX IF NOT EXISTS es_delivery_sender_history ON es_delivery(sender_id, created_at DESC, delivery_id DESC);
CREATE INDEX IF NOT EXISTS es_delivery_content_reference ON es_delivery(space_type, owner_id, content_path) WHERE state IN ('pending', 'downloaded');
CREATE TABLE IF NOT EXISTS es_delivery_preference (
    recipient_id bigint NOT NULL CHECK (recipient_id > 0),
    sender_id bigint NOT NULL CHECK (sender_id > 0 AND sender_id != recipient_id),
    mode varchar(16) NOT NULL CHECK (mode IN ('manual', 'auto', 'blocked')),
    updated_at timestamp NOT NULL,
    PRIMARY KEY(recipient_id, sender_id)
);
