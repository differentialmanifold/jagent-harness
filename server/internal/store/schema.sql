CREATE TABLE IF NOT EXISTS harness_instances (
    id VARCHAR(64) PRIMARY KEY, heartbeat BIGINT NOT NULL
);
CREATE TABLE IF NOT EXISTS harness_cluster (
    id INTEGER PRIMARY KEY, feishu_worker VARCHAR(64) NOT NULL
);
INSERT INTO harness_cluster(id,feishu_worker) SELECT 1,'' WHERE NOT EXISTS (SELECT 1 FROM harness_cluster WHERE id=1);

CREATE TABLE IF NOT EXISTS harness_users (
    id TEXT PRIMARY KEY, name TEXT NOT NULL, active BOOLEAN NOT NULL,
    username TEXT UNIQUE, password_hash TEXT, token_hash TEXT UNIQUE, created_at BIGINT NOT NULL
);
CREATE TABLE IF NOT EXISTS harness_access (
    secret_hash TEXT PRIMARY KEY, user_id TEXT NOT NULL, expires_at BIGINT NOT NULL,
    device_id TEXT, can_setup BOOLEAN NOT NULL DEFAULT false
);
CREATE INDEX IF NOT EXISTS harness_access_user ON harness_access(user_id);
CREATE TABLE IF NOT EXISTS harness_agent_tokens (
    id TEXT PRIMARY KEY, user_id TEXT NOT NULL, name TEXT NOT NULL,
    secret_hash TEXT UNIQUE NOT NULL, created_at BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS harness_agent_tokens_user ON harness_agent_tokens(user_id,created_at);
CREATE TABLE IF NOT EXISTS harness_pairings (
    code TEXT PRIMARY KEY, id TEXT UNIQUE NOT NULL, claim_hash TEXT UNIQUE NOT NULL,
    purpose TEXT NOT NULL, metadata TEXT NOT NULL, expires_at BIGINT NOT NULL,
    user_id TEXT, session_hash TEXT
);
CREATE TABLE IF NOT EXISTS harness_devices (
    owner TEXT NOT NULL, id TEXT NOT NULL, secret_hash TEXT UNIQUE NOT NULL, descriptor TEXT NOT NULL,
    last_seen BIGINT NOT NULL, hidden BOOLEAN NOT NULL,
    revoked_at BIGINT NOT NULL DEFAULT 0, PRIMARY KEY(owner,id)
);
CREATE TABLE IF NOT EXISTS harness_contacts (
    owner TEXT NOT NULL, peer TEXT NOT NULL, label TEXT NOT NULL, PRIMARY KEY(owner,peer)
);
CREATE TABLE IF NOT EXISTS harness_contact_messages (
    id TEXT PRIMARY KEY, sender TEXT NOT NULL, recipient TEXT NOT NULL, body TEXT NOT NULL, created BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS harness_contact_thread ON harness_contact_messages(sender,recipient,created);
CREATE TABLE IF NOT EXISTS harness_default_device (
    owner TEXT PRIMARY KEY, device_id TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS harness_projects (
    owner TEXT NOT NULL, id TEXT NOT NULL, agent TEXT NOT NULL, name TEXT NOT NULL,
    device_id TEXT NOT NULL, workspace TEXT NOT NULL, tools TEXT NOT NULL, PRIMARY KEY(owner,id)
);
CREATE TABLE IF NOT EXISTS harness_sessions (
    owner TEXT NOT NULL, id TEXT NOT NULL, project TEXT NOT NULL, title TEXT NOT NULL,
    created_at BIGINT NOT NULL, updated_at BIGINT NOT NULL, PRIMARY KEY(owner,id)
);
CREATE INDEX IF NOT EXISTS harness_recent ON harness_sessions(updated_at);
CREATE INDEX IF NOT EXISTS harness_session_project ON harness_sessions(owner,project);
CREATE TABLE IF NOT EXISTS harness_runs (
    owner TEXT NOT NULL, id TEXT NOT NULL, session TEXT NOT NULL, device_id TEXT NOT NULL,
    phase TEXT NOT NULL, cancelled BOOLEAN NOT NULL, job TEXT NOT NULL, response TEXT NOT NULL,
    pending TEXT NOT NULL, started_at BIGINT NOT NULL, worker_id TEXT NOT NULL DEFAULT '', PRIMARY KEY(owner,id)
);
CREATE UNIQUE INDEX IF NOT EXISTS harness_active_session ON harness_runs(owner,session)
    WHERE phase IN ('QUEUED','CLAIMED','RUNNING');
CREATE INDEX IF NOT EXISTS harness_run_worker ON harness_runs(worker_id) WHERE phase IN ('RUNNING','CLAIMED');
CREATE INDEX IF NOT EXISTS harness_ready_device ON harness_runs(owner,device_id,id)
    WHERE device_id<>'' AND phase IN ('QUEUED','CLAIMED') AND worker_id='' AND NOT cancelled;
CREATE INDEX IF NOT EXISTS harness_device_jobs ON harness_runs(owner,device_id,phase,started_at);
CREATE TABLE IF NOT EXISTS harness_messages (
    owner TEXT NOT NULL, session TEXT NOT NULL, seq BIGINT NOT NULL, id TEXT NOT NULL,
    run TEXT NOT NULL, body TEXT NOT NULL, created_at BIGINT NOT NULL, PRIMARY KEY(owner,session,seq)
);
CREATE INDEX IF NOT EXISTS harness_messages_run ON harness_messages(owner,run,session,seq);
CREATE TABLE IF NOT EXISTS harness_events (
    owner TEXT NOT NULL, session TEXT NOT NULL, seq BIGINT NOT NULL, run TEXT NOT NULL,
    body TEXT NOT NULL, PRIMARY KEY(owner,session,seq)
);
CREATE INDEX IF NOT EXISTS harness_events_run ON harness_events(owner,run,seq);
CREATE TABLE IF NOT EXISTS harness_inputs (
    owner TEXT NOT NULL, run TEXT NOT NULL, id TEXT NOT NULL, body TEXT NOT NULL,
    created_at BIGINT NOT NULL, applied BOOLEAN NOT NULL, PRIMARY KEY(owner,run,id)
);

CREATE TABLE IF NOT EXISTS harness_models (owner TEXT PRIMARY KEY,revision BIGINT NOT NULL,content TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS harness_knowledge (owner TEXT NOT NULL,scope TEXT NOT NULL,path TEXT NOT NULL,content TEXT NOT NULL,media TEXT NOT NULL,created BIGINT NOT NULL,updated BIGINT NOT NULL,PRIMARY KEY(owner,scope,path));

CREATE TABLE IF NOT EXISTS harness_agents (
    owner TEXT NOT NULL,id TEXT NOT NULL,revision BIGINT NOT NULL,profile TEXT NOT NULL,enabled BOOLEAN NOT NULL,PRIMARY KEY(owner,id)
);
CREATE TABLE IF NOT EXISTS harness_agent_settings (
    owner TEXT PRIMARY KEY, review BOOLEAN NOT NULL DEFAULT true, recovery BOOLEAN NOT NULL DEFAULT true,
    proactive BOOLEAN NOT NULL DEFAULT false
);
CREATE TABLE IF NOT EXISTS harness_conversations (
    owner TEXT NOT NULL,id TEXT NOT NULL,agent TEXT NOT NULL,created BIGINT NOT NULL,PRIMARY KEY(owner,id)
);
CREATE TABLE IF NOT EXISTS harness_inbox (
    owner TEXT NOT NULL,id TEXT NOT NULL,agent TEXT NOT NULL,session TEXT NOT NULL,source TEXT NOT NULL,body TEXT NOT NULL,
    status TEXT NOT NULL,answer TEXT NOT NULL,error TEXT NOT NULL,created BIGINT NOT NULL,run TEXT NOT NULL,worker_id TEXT NOT NULL DEFAULT '',PRIMARY KEY(owner,id)
);
DROP INDEX IF EXISTS harness_agent_decision;
CREATE UNIQUE INDEX IF NOT EXISTS harness_session_decision ON harness_inbox(owner,session) WHERE status IN ('RUNNING','WAITING_REPAIR');
CREATE INDEX IF NOT EXISTS harness_inbox_session ON harness_inbox(owner,session,created,id);
CREATE INDEX IF NOT EXISTS harness_inbox_run ON harness_inbox(owner,run);
CREATE TABLE IF NOT EXISTS harness_delegations (
    owner TEXT NOT NULL,run TEXT NOT NULL,agent TEXT NOT NULL,conversation TEXT NOT NULL,task TEXT NOT NULL,read_only BOOLEAN NOT NULL,PRIMARY KEY(owner,run)
);
CREATE TABLE IF NOT EXISTS harness_tasks (
    owner TEXT NOT NULL,id TEXT NOT NULL,agent TEXT NOT NULL,conversation TEXT NOT NULL,revision BIGINT NOT NULL,due BIGINT NOT NULL,body TEXT NOT NULL,PRIMARY KEY(owner,id)
);
CREATE TABLE IF NOT EXISTS harness_changes (
    owner TEXT NOT NULL,id TEXT NOT NULL,agent TEXT NOT NULL,revision BIGINT NOT NULL,body TEXT NOT NULL,
    resource TEXT NOT NULL,sequence BIGINT NOT NULL,PRIMARY KEY(owner,id),UNIQUE(owner,resource,sequence)
);

CREATE TABLE IF NOT EXISTS harness_resource_blocks (
  owner TEXT NOT NULL, agent TEXT NOT NULL, kind TEXT NOT NULL, name TEXT NOT NULL,
  PRIMARY KEY(owner,agent,kind,name)
);
CREATE TABLE IF NOT EXISTS harness_project_resources (
  owner TEXT NOT NULL, session TEXT NOT NULL, agent TEXT NOT NULL, selection TEXT NOT NULL,
  PRIMARY KEY(owner,session)
);
CREATE TABLE IF NOT EXISTS harness_mcp (owner TEXT NOT NULL,scope TEXT NOT NULL,content TEXT NOT NULL,PRIMARY KEY(owner,scope));
CREATE TABLE IF NOT EXISTS harness_skills (owner TEXT NOT NULL,session TEXT NOT NULL,path TEXT NOT NULL,digest TEXT NOT NULL,bindings TEXT NOT NULL,PRIMARY KEY(owner,session,path));

CREATE TABLE IF NOT EXISTS harness_feishu_requests (
    id VARCHAR(64) PRIMARY KEY, worker_id VARCHAR(64) NOT NULL, owner TEXT NOT NULL, agent TEXT NOT NULL,
    payload TEXT NOT NULL, result TEXT NOT NULL, expires BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS harness_feishu_pending ON harness_feishu_requests(worker_id,expires);
CREATE TABLE IF NOT EXISTS harness_feishu (
    owner TEXT NOT NULL, agent TEXT NOT NULL, app TEXT NOT NULL, secret TEXT NOT NULL,
    brand TEXT NOT NULL, recipient TEXT NOT NULL, session TEXT NOT NULL, enabled BOOLEAN NOT NULL,
    PRIMARY KEY(owner,agent)
);
CREATE TABLE IF NOT EXISTS harness_reply_target (
    owner TEXT NOT NULL, id TEXT NOT NULL, app TEXT NOT NULL, recipient TEXT NOT NULL,
    delivered BOOLEAN NOT NULL DEFAULT false, attempts INTEGER NOT NULL DEFAULT 0,
    next_at BIGINT NOT NULL DEFAULT 0, problem TEXT NOT NULL DEFAULT '', PRIMARY KEY(owner,id)
);

CREATE TABLE IF NOT EXISTS harness_tool_settings(owner TEXT PRIMARY KEY, skill BOOLEAN NOT NULL);
CREATE TABLE IF NOT EXISTS harness_run_models(owner TEXT NOT NULL, id TEXT NOT NULL, config TEXT NOT NULL,timeout BIGINT NOT NULL,PRIMARY KEY(owner,id));
CREATE TABLE IF NOT EXISTS harness_compactions(owner TEXT NOT NULL,session TEXT NOT NULL,seq BIGINT NOT NULL,summary TEXT NOT NULL,PRIMARY KEY(owner,session));

CREATE TABLE IF NOT EXISTS harness_message_meta(owner TEXT NOT NULL,id TEXT NOT NULL,turn TEXT NOT NULL,role TEXT NOT NULL,outcome TEXT NOT NULL,visible BOOLEAN NOT NULL,PRIMARY KEY(owner,id));
CREATE INDEX IF NOT EXISTS harness_message_turn ON harness_message_meta(owner,turn);

CREATE TABLE IF NOT EXISTS harness_message_images(owner TEXT NOT NULL,session TEXT NOT NULL,id TEXT NOT NULL,images TEXT NOT NULL,PRIMARY KEY(owner,session,id));
CREATE TABLE IF NOT EXISTS harness_selected_images(owner TEXT NOT NULL,run TEXT NOT NULL,images TEXT NOT NULL,PRIMARY KEY(owner,run));

CREATE TABLE IF NOT EXISTS harness_transcripts(owner TEXT NOT NULL,session TEXT NOT NULL,id TEXT NOT NULL,body TEXT NOT NULL,PRIMARY KEY(owner,session,id));

CREATE TABLE IF NOT EXISTS harness_chat_origins(owner TEXT NOT NULL,id TEXT NOT NULL,agent TEXT NOT NULL,session TEXT NOT NULL,task TEXT NOT NULL,model TEXT NOT NULL,chain TEXT NOT NULL,PRIMARY KEY(owner,id));

CREATE TABLE IF NOT EXISTS harness_closed_inputs(owner TEXT NOT NULL,run TEXT NOT NULL,PRIMARY KEY(owner,run));

CREATE TABLE IF NOT EXISTS harness_event_cursor(owner TEXT NOT NULL,session TEXT NOT NULL,id TEXT NOT NULL,seq BIGINT NOT NULL,PRIMARY KEY(owner,session,id));

CREATE TABLE IF NOT EXISTS harness_project_output_limits (
 owner TEXT NOT NULL, project TEXT NOT NULL, bytes INTEGER NOT NULL, PRIMARY KEY(owner,project)
);
-- A recovery receipt is a normal visible JAgent conversation. This checkpoint
-- identifies the model exchange that can resume without replaying tool input.
CREATE TABLE IF NOT EXISTS harness_context_recoveries (
 owner TEXT NOT NULL, run TEXT NOT NULL, session TEXT NOT NULL, turn TEXT NOT NULL,
 receipt TEXT NOT NULL, chat TEXT NOT NULL, PRIMARY KEY(owner,run), UNIQUE(owner,chat)
);

CREATE TABLE IF NOT EXISTS harness_review_chats (
 owner TEXT NOT NULL, session TEXT NOT NULL, agent TEXT NOT NULL, source_session TEXT NOT NULL,
 PRIMARY KEY(owner,session)
);
CREATE INDEX IF NOT EXISTS harness_reviews_agent ON harness_review_chats(owner,agent);
CREATE INDEX IF NOT EXISTS harness_reviews_source ON harness_review_chats(owner,source_session);
CREATE INDEX IF NOT EXISTS harness_delegated_conversation ON harness_delegations(owner,conversation);
CREATE INDEX IF NOT EXISTS harness_conversation_checks ON harness_tasks(owner,conversation) WHERE due>0;

-- A user request may span several project runs, callbacks and scheduled checks.
CREATE TABLE IF NOT EXISTS harness_work_links (
 owner TEXT NOT NULL, session TEXT NOT NULL, member TEXT NOT NULL, root TEXT NOT NULL,
 PRIMARY KEY(owner,session,member)
);
CREATE INDEX IF NOT EXISTS harness_work_root ON harness_work_links(owner,session,root);

-- answered_run also preserves plain replies for follow-ups and manual Review.
-- reviewed means automatic processing was skipped or claimed, regardless of resolution.
CREATE TABLE IF NOT EXISTS harness_problems (
 owner TEXT NOT NULL, session TEXT NOT NULL, root TEXT NOT NULL, question TEXT NOT NULL,
 created BIGINT NOT NULL, answered_run TEXT NOT NULL DEFAULT '', reviewed BOOLEAN NOT NULL DEFAULT false,
 PRIMARY KEY(owner,session,root)
);
CREATE INDEX IF NOT EXISTS harness_problems_reply ON harness_problems(owner,session,answered_run);
CREATE INDEX IF NOT EXISTS harness_problems_pending ON harness_problems(created,root) WHERE NOT reviewed AND answered_run<>'';

-- One wiki per account. agent records which Agent authored the entry.
CREATE TABLE IF NOT EXISTS harness_wiki (
 owner TEXT NOT NULL, id TEXT NOT NULL, agent TEXT NOT NULL, path TEXT NOT NULL,
 content TEXT NOT NULL, keywords TEXT NOT NULL, topic TEXT NOT NULL, length INTEGER NOT NULL,
 version BIGINT NOT NULL, reviewed_at BIGINT NOT NULL DEFAULT 0, PRIMARY KEY(owner,id), UNIQUE(owner,path)
);
CREATE INDEX IF NOT EXISTS harness_wiki_review ON harness_wiki(owner,reviewed_at,version,id);
CREATE TABLE IF NOT EXISTS harness_wiki_terms (
 owner TEXT NOT NULL, id TEXT NOT NULL, term TEXT NOT NULL, frequency INTEGER NOT NULL, keyword BOOLEAN NOT NULL,
 PRIMARY KEY(owner,id,term),
 FOREIGN KEY(owner,id) REFERENCES harness_wiki(owner,id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS harness_wiki_lookup ON harness_wiki_terms(owner,term,id);
CREATE TABLE IF NOT EXISTS harness_dreams (
 owner TEXT PRIMARY KEY, insights TEXT NOT NULL
);

-- One private product-improvement workspace per deployment. The existing
-- inbox owns scheduling, concurrency and crash recovery for its jobs.
CREATE TABLE IF NOT EXISTS harness_evolution (
 id INTEGER PRIMARY KEY, enabled BOOLEAN NOT NULL DEFAULT true, retry_at BIGINT NOT NULL DEFAULT 0,
 study_at BIGINT NOT NULL DEFAULT 0, revision TEXT NOT NULL DEFAULT '', approved_model TEXT NOT NULL DEFAULT ''
);
INSERT INTO harness_evolution(id,enabled) VALUES(1,true) ON CONFLICT DO NOTHING;
-- One recovery estimate per approved model fingerprint, shared by replicas.
CREATE TABLE IF NOT EXISTS harness_evolution_quota (
 model_id TEXT PRIMARY KEY, first_at BIGINT NOT NULL, blocked_until BIGINT NOT NULL, estimate_ms BIGINT NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS harness_evolution_issues (
 id TEXT PRIMARY KEY, title TEXT NOT NULL, category TEXT NOT NULL, state TEXT NOT NULL,
 occurrences INTEGER NOT NULL, resolution TEXT NOT NULL, created BIGINT NOT NULL, updated BIGINT NOT NULL
);
CREATE TABLE IF NOT EXISTS harness_evolution_entries (
 id TEXT PRIMARY KEY, issue TEXT NOT NULL, author TEXT NOT NULL, kind TEXT NOT NULL, content TEXT NOT NULL, created BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS harness_evolution_thread ON harness_evolution_entries(issue,created,id);
CREATE INDEX IF NOT EXISTS harness_evolution_activity ON harness_evolution_entries(created,id);
CREATE TABLE IF NOT EXISTS harness_evolution_examples (
 issue TEXT NOT NULL, owner TEXT NOT NULL, root TEXT NOT NULL, PRIMARY KEY(issue,owner,root)
);
CREATE TABLE IF NOT EXISTS harness_evolution_seen (
 owner TEXT NOT NULL, root TEXT NOT NULL, PRIMARY KEY(owner,root)
);
DROP INDEX IF EXISTS harness_evolution_outcomes;
CREATE INDEX IF NOT EXISTS harness_failed_inbox ON harness_inbox(owner,run) WHERE status='FAILED';
CREATE INDEX IF NOT EXISTS harness_interrupted_runs ON harness_runs(owner,id) WHERE phase='INTERRUPTED';
CREATE INDEX IF NOT EXISTS harness_failed_deliveries ON harness_reply_target(owner,id) WHERE NOT delivered AND attempts>=5;
CREATE INDEX IF NOT EXISTS harness_work_member ON harness_work_links(owner,member);
CREATE INDEX IF NOT EXISTS harness_evolution_oldest ON harness_inbox(created,owner,run)
 WHERE source IN ('USER','FEISHU') AND status IN ('DONE','FAILED');

CREATE TABLE IF NOT EXISTS harness_schedules (
 owner TEXT NOT NULL, agent TEXT NOT NULL, id TEXT NOT NULL, revision BIGINT NOT NULL,
 title TEXT NOT NULL, prompt TEXT NOT NULL, cron TEXT NOT NULL,
 enabled BOOLEAN NOT NULL, next_at BIGINT NOT NULL, retry_at BIGINT NOT NULL DEFAULT 0,
 attempts INTEGER NOT NULL DEFAULT 0, last_receipt TEXT NOT NULL DEFAULT '', PRIMARY KEY(owner,agent,id)
);
CREATE INDEX IF NOT EXISTS harness_schedule_due ON harness_schedules(next_at,owner,agent,id) WHERE enabled;
CREATE INDEX IF NOT EXISTS harness_schedule_retry ON harness_schedules(retry_at) WHERE enabled AND retry_at>0;

-- Only unfinished work participates in periodic dispatch.
CREATE INDEX IF NOT EXISTS harness_pending_inbox ON harness_inbox(owner,session,created,id) WHERE status='PENDING';
DROP INDEX IF EXISTS harness_ready_inbox;
DROP INDEX IF EXISTS harness_inbox_priority;
CREATE INDEX IF NOT EXISTS harness_dispatch_priority ON harness_inbox(
    (CASE WHEN source='CONTEXT_REPAIR' THEN 0 WHEN source IN ('USER','FEISHU') THEN 1
          WHEN source IN ('KNOWLEDGE_REVIEW','WIKI_DREAM') THEN 3 WHEN source='EVOLUTION' THEN 4 ELSE 2 END),created,owner,id
) WHERE status='PENDING';
CREATE INDEX IF NOT EXISTS harness_due_tasks ON harness_tasks(due,owner,id) WHERE due>0;
CREATE INDEX IF NOT EXISTS harness_due_replies ON harness_reply_target(next_at,owner,id) WHERE NOT delivered AND attempts<5;
CREATE INDEX IF NOT EXISTS harness_queued ON harness_runs(started_at,owner,id) WHERE phase='QUEUED';
CREATE INDEX IF NOT EXISTS harness_cancelled ON harness_runs(owner,id) WHERE cancelled AND phase IN ('RUNNING','CLAIMED');

CREATE TABLE IF NOT EXISTS harness_device_requests (
    owner TEXT NOT NULL, device_id TEXT NOT NULL, id TEXT NOT NULL, kind TEXT NOT NULL,
    payload TEXT NOT NULL, retry_at BIGINT NOT NULL, expires BIGINT NOT NULL, result TEXT NOT NULL,
    PRIMARY KEY(owner,device_id,id)
);
CREATE INDEX IF NOT EXISTS harness_request_pending ON harness_device_requests(retry_at) WHERE result='';
CREATE TABLE IF NOT EXISTS harness_files (
    owner TEXT NOT NULL, session TEXT NOT NULL, id TEXT NOT NULL, name TEXT NOT NULL,
    media_type TEXT NOT NULL, size BIGINT NOT NULL, content BYTEA NOT NULL,
    PRIMARY KEY(owner,session,id)
);
CREATE TABLE IF NOT EXISTS harness_outputs (
    owner TEXT NOT NULL, session TEXT NOT NULL, id TEXT NOT NULL, device_id TEXT NOT NULL, content BYTEA,
    PRIMARY KEY(owner,session,id)
);
CREATE TABLE IF NOT EXISTS harness_login_attempts (
    subject TEXT PRIMARY KEY, expires BIGINT NOT NULL, attempts INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS harness_login_expiry ON harness_login_attempts(expires);
