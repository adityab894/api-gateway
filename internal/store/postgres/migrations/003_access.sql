-- The registry lives in public in a dedicated database.
CREATE TABLE public.registry_roles (
    principal name NOT NULL,
    permission text NOT NULL CHECK (permission IN ('operator','approver')),
    PRIMARY KEY(principal,permission)
);
-- Bootstrap the migration login for local operation. Remove these grants after provisioning.
INSERT INTO public.registry_roles VALUES (session_user,'operator'),(session_user,'approver');

-- Never grandfather self-asserted waivers.
WITH revoked AS (
    UPDATE public.change_consumers SET status='notified',approver='',updated_at=now()
    WHERE status IN ('waived','exempt') RETURNING change_id,consumer_name
)
INSERT INTO public.audit_events(change_id,actor,action,after_state)
SELECT change_id, session_user,'approval.revalidate:'||consumer_name,'notified' FROM revoked;

CREATE FUNCTION public.ss_status(cid text, cname text, desired text)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE
    prior text;
    approval text := '';
    required_permission text := 'operator';
BEGIN
    IF desired IN ('waived','exempt') THEN
        required_permission := 'approver';
        approval := session_user;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM public.registry_roles
                   WHERE principal=session_user AND permission=required_permission) THEN
        RAISE EXCEPTION 'registry permission denied' USING ERRCODE='42501';
    END IF;
    SELECT status INTO prior FROM public.change_consumers
        WHERE change_id=cid AND consumer_name=cname FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'consumer not found' USING ERRCODE='P0002';
    END IF;
    UPDATE public.change_consumers SET status=desired,approver=approval,updated_at=now()
        WHERE change_id=cid AND consumer_name=cname;
    INSERT INTO public.audit_events(change_id,actor,action,before_state,after_state)
        VALUES(cid,session_user,'consumer.status:'||cname,prior,desired);
END;
$$;
REVOKE ALL ON FUNCTION public.ss_status(text,text,text) FROM PUBLIC;

CREATE TABLE public.counter_state (
    asset_urn text PRIMARY KEY,
    generation text NOT NULL,
    reading bigint NOT NULL,
    sampled_at timestamptz NOT NULL,
    continuous_since timestamptz NOT NULL
);
