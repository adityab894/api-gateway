-- Example for a dedicated orders database with a bigint old_id. Apply after source.sql.
-- Replace the sample table and role before installing on a real service.
CREATE VIEW public.legacy_orders AS
 SELECT public.observe_old_id(old_id) AS old_id FROM public.orders;
GRANT EXECUTE ON FUNCTION public.observe_old_id(bigint) TO legacy_app;
GRANT SELECT ON public.legacy_orders TO legacy_app;
REVOKE ALL ON public.orders FROM legacy_app;

CREATE FUNCTION public.observe_old_write() RETURNS trigger
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 PERFORM nextval('public.old_id_reads'::regclass);
 RETURN NULL;
END;
$$;
REVOKE ALL ON FUNCTION public.observe_old_write() FROM PUBLIC;
CREATE TRIGGER track_old_id BEFORE INSERT OR UPDATE OF old_id OR DELETE OR TRUNCATE ON public.orders
 FOR EACH STATEMENT EXECUTE FUNCTION public.observe_old_write();
