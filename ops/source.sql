-- Example for a dedicated source database. Replace the URN and epoch before deployment.
-- Run as the owner. The read-only collector needs SELECT on the view only.
CREATE SEQUENCE public.old_id_reads CACHE 1 NO CYCLE;
CREATE VIEW public.schemasync_counters AS
SELECT 'pg://demo/public.orders.old_id'::text AS asset_urn, 'v1'::text AS generation,
       CASE WHEN is_called THEN last_value ELSE 0 END AS reading
FROM public.old_id_reads;

-- Use this wrapper in the protected access view instead of exposing the old column directly.
CREATE FUNCTION public.observe_old_id(value bigint) RETURNS bigint
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
    PERFORM nextval('public.old_id_reads'::regclass);
    RETURN value;
END;
$$;
REVOKE ALL ON FUNCTION public.observe_old_id(bigint) FROM PUBLIC;
