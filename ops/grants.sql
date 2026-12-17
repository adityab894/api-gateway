-- Run with psql on a dedicated registry after creating the personal and service logins.
-- Supply operator_login, approver_login, gate_login, ingest_login and collector_login via -v.
BEGIN;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO :"operator_login", :"approver_login", :"gate_login", :"ingest_login", :"collector_login";
GRANT EXECUTE ON FUNCTION public.ss_status(text,text,text) TO :"operator_login", :"approver_login";
INSERT INTO public.registry_roles(principal,permission)
 VALUES (:'operator_login','operator'),(:'approver_login','approver') ON CONFLICT DO NOTHING;
GRANT SELECT ON public.audit_events,public.changes,public.change_consumers,public.evidence,public.monitoring,public.counter_state,public.ss_stream_coverage TO :"gate_login";
GRANT EXECUTE ON FUNCTION public.ss_record(bytea,text,boolean) TO :"ingest_login";
GRANT SELECT, INSERT, UPDATE ON public.counter_state TO :"collector_login";
GRANT INSERT ON public.evidence TO :"collector_login";
GRANT USAGE ON SEQUENCE public.evidence_id_seq TO :"collector_login";
COMMIT;
