\set ON_ERROR_STOP on
BEGIN;
GRANT SELECT (id,scope,seen,healthy) ON operational_hosts TO fcp_worker;
GRANT SELECT (id,enabled) ON lines TO fcp_worker;
GRANT SELECT (id) ON available_lines TO fcp_worker;
GRANT SELECT (deployment,revision,summary) ON release_history TO fcp_worker;
GRANT SELECT, UPDATE ON resource_jobs TO fcp_worker;
GRANT INSERT ON resource_events TO fcp_worker;
GRANT USAGE ON SEQUENCE resource_events_seq_seq TO fcp_worker;
GRANT SELECT, INSERT, UPDATE ON notices, operation_alerts TO fcp_worker;
GRANT INSERT ON mailbox TO fcp_worker;
GRANT SELECT(failures),UPDATE(observed,elapsed,failures) ON worker_heartbeat TO fcp_worker;
COMMIT;
