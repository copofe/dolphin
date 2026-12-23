CREATE TABLE IF NOT EXISTS providers (
    id          VARCHAR(64)  PRIMARY KEY,
    driver_id   VARCHAR(128) NOT NULL,
    name        VARCHAR(128) NOT NULL,
    enabled     BOOLEAN      NOT NULL DEFAULT TRUE,
    region      VARCHAR(64)  NOT NULL DEFAULT '',
    base_url    VARCHAR(512) NOT NULL DEFAULT '',
    settings    TEXT         NOT NULL DEFAULT '{}' CHECK (json_valid(settings)),
    created_at  TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at  TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS provider_accounts (
    id                VARCHAR(64)  PRIMARY KEY,
    provider_id       VARCHAR(64)  NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
    name              VARCHAR(128) NOT NULL,
    secret_ciphertext TEXT         NOT NULL,
    fingerprint       VARCHAR(64)  NOT NULL,
    max_concurrent    INTEGER NOT NULL DEFAULT 0,
    rpm_limit         INTEGER NOT NULL DEFAULT 0,
    priority          INTEGER      NOT NULL DEFAULT 1 CHECK (priority >= 0),
    enabled           BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at        TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at        TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_provider_accounts_provider ON provider_accounts(provider_id, enabled);

CREATE TABLE IF NOT EXISTS model_configs (
    provider_id    VARCHAR(64)  NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
    model_id       VARCHAR(128) NOT NULL,
    is_custom      BOOLEAN      NOT NULL DEFAULT FALSE,
    operation      VARCHAR(16)  NOT NULL CHECK (operation IN ('tts', 'asr')),
    display_name   VARCHAR(128) NOT NULL DEFAULT '',
    public_id      VARCHAR(192) NOT NULL UNIQUE,
    enabled        BOOLEAN      NOT NULL DEFAULT TRUE,
    default_voice  VARCHAR(256) NOT NULL DEFAULT '',
    voice_policy   VARCHAR(16)  NOT NULL DEFAULT 'selected' CHECK (voice_policy IN ('all', 'selected')),
    enabled_voices TEXT         NOT NULL DEFAULT '[]' CHECK (json_valid(enabled_voices)),
    custom_voices  TEXT         NOT NULL DEFAULT '[]' CHECK (json_valid(custom_voices)),
    spec           TEXT         NOT NULL DEFAULT '{}' CHECK (json_valid(spec)),
    updated_at     TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (provider_id, model_id)
);
CREATE INDEX IF NOT EXISTS idx_model_configs_enabled ON model_configs(enabled, operation);

CREATE TABLE IF NOT EXISTS voices (
    id                 VARCHAR(64)  PRIMARY KEY,
    provider_id        VARCHAR(64)  NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
    account_id         VARCHAR(64)  NOT NULL DEFAULT '',
    model_id           VARCHAR(128) NOT NULL DEFAULT '',
    voice_id           VARCHAR(256) NOT NULL,
    name               VARCHAR(128) NOT NULL DEFAULT '',
    source             VARCHAR(16)  NOT NULL CHECK (source IN ('clone', 'design')),
    status             VARCHAR(16)  NOT NULL DEFAULT 'ready' CHECK (status IN ('training', 'ready', 'failed')),
    status_message     TEXT         NOT NULL DEFAULT '',
    creator_api_key_id VARCHAR(64)  NOT NULL DEFAULT '',
    languages          TEXT         NOT NULL DEFAULT '[]' CHECK (json_valid(languages)),
    prompt             TEXT         NOT NULL DEFAULT '',
    preview_text       TEXT         NOT NULL DEFAULT '',
    preview_format     VARCHAR(16)  NOT NULL DEFAULT '',
    preview_url        VARCHAR(512) NOT NULL DEFAULT '',
    metadata           TEXT         NOT NULL DEFAULT '{}' CHECK (json_valid(metadata)),
    created_at         TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at         TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(provider_id, model_id, voice_id)
);
CREATE INDEX IF NOT EXISTS idx_voices_provider_model ON voices(provider_id, model_id);
CREATE INDEX IF NOT EXISTS idx_voices_provider_voice ON voices(provider_id, voice_id);

CREATE TABLE IF NOT EXISTS plugins (
    id               VARCHAR(64)  PRIMARY KEY,
    source           VARCHAR(16)  NOT NULL DEFAULT 'ui'     CHECK (source IN ('ui', 'dir', 'config')),
    transport        VARCHAR(16)  NOT NULL DEFAULT 'remote' CHECK (transport IN ('remote', 'process', 'script')),
    enabled          BOOLEAN      NOT NULL DEFAULT TRUE,
    priority         INTEGER      NOT NULL DEFAULT 100,
    endpoint         VARCHAR(512) NOT NULL DEFAULT '',
    token_ciphertext TEXT         NOT NULL DEFAULT '',
    timeout_ms       INTEGER      NOT NULL DEFAULT 30000,
    fail_policy      VARCHAR(16)  NOT NULL DEFAULT 'open'   CHECK (fail_policy IN ('open', 'closed')),
    options          TEXT         NOT NULL DEFAULT '{}'     CHECK (json_valid(options)),
    created_at       TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at       TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS routes (
    id                   VARCHAR(128) PRIMARY KEY,
    type                 VARCHAR(16)  NOT NULL CHECK (type IN ('asr', 'tts')),
    description          TEXT         NOT NULL DEFAULT '',
    strategy             VARCHAR(24)  NOT NULL DEFAULT 'failover' CHECK (strategy IN ('failover', 'weight', 'lowest_ttfa')),
    pinned_target        VARCHAR(192) NOT NULL DEFAULT '',
    on_unsupported_param VARCHAR(16)  NOT NULL DEFAULT 'ignore' CHECK (on_unsupported_param IN ('ignore', 'error')),
    targets              TEXT         NOT NULL DEFAULT '[]' CHECK (json_valid(targets)),
    rules                TEXT         NOT NULL DEFAULT '[]' CHECK (json_valid(rules)),
    enabled              BOOLEAN      NOT NULL DEFAULT TRUE,
    updated_at           TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS api_keys (
    id                   VARCHAR(64)  PRIMARY KEY,
    name                 VARCHAR(128) NOT NULL,
    key_hash             VARCHAR(128) NOT NULL UNIQUE,
    key_prefix           VARCHAR(24)  NOT NULL,
    key_ciphertext       TEXT         NOT NULL DEFAULT '',
    scopes               TEXT         NOT NULL DEFAULT '["tts","asr"]' CHECK (json_valid(scopes)),
    allowed_models       TEXT         NOT NULL DEFAULT '[]' CHECK (json_valid(allowed_models)),
    max_voices           INTEGER      NOT NULL DEFAULT 0 CHECK (max_voices >= 0),
    max_concurrent       INTEGER NOT NULL DEFAULT 0,
    rpm_limit            INTEGER      NOT NULL DEFAULT 0 CHECK (rpm_limit >= 0),
    daily_char_limit     INTEGER      NOT NULL DEFAULT 0 CHECK (daily_char_limit >= 0),
    daily_audio_ms_limit INTEGER      NOT NULL DEFAULT 0 CHECK (daily_audio_ms_limit >= 0),
    status               VARCHAR(16)  NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'revoked')),
    expires_at           TIMESTAMP,
    last_used_at         TIMESTAMP,
    created_at           TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_api_keys_status ON api_keys(status);

CREATE TABLE IF NOT EXISTS usage_events (
    id              INTEGER      PRIMARY KEY AUTOINCREMENT,
    request_id      VARCHAR(64)  NOT NULL,
    api_key_id      VARCHAR(64)  NOT NULL DEFAULT '',
    provider_id     VARCHAR(64)  NOT NULL DEFAULT '',
    model_public_id VARCHAR(192) NOT NULL DEFAULT '',
    route_id        VARCHAR(128) NOT NULL DEFAULT '',
    route_attempts  INTEGER      NOT NULL DEFAULT 1,
    operation       VARCHAR(16)  NOT NULL,
    mode            VARCHAR(24)  NOT NULL,
    status_code     INTEGER      NOT NULL,
    ttfa_ms         INTEGER      NOT NULL DEFAULT 0,
    duration_ms     INTEGER      NOT NULL DEFAULT 0,
    chars           INTEGER      NOT NULL DEFAULT 0,
    audio_ms        INTEGER      NOT NULL DEFAULT 0,
    created_at      TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_usage_events_created ON usage_events(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_usage_events_model ON usage_events(model_public_id, created_at DESC);

CREATE TABLE IF NOT EXISTS admin_users (
    username      VARCHAR(64)  PRIMARY KEY,
    password_hash TEXT         NOT NULL,
    created_at    TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at    TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS admin_sessions (
    token_hash  VARCHAR(128) PRIMARY KEY,
    username    VARCHAR(64)  NOT NULL REFERENCES admin_users(username) ON DELETE CASCADE,
    expires_at  TIMESTAMP    NOT NULL,
    created_at  TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_admin_sessions_expires ON admin_sessions(expires_at);

CREATE TABLE IF NOT EXISTS audit_logs (
    id            INTEGER      PRIMARY KEY AUTOINCREMENT,
    actor         VARCHAR(64)  NOT NULL,
    action        VARCHAR(64)  NOT NULL,
    resource_type VARCHAR(64)  NOT NULL,
    resource_id   VARCHAR(192) NOT NULL,
    detail        TEXT         NOT NULL DEFAULT '{}' CHECK (json_valid(detail)),
    created_at    TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_audit_logs_created ON audit_logs(created_at DESC);
