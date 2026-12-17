CREATE TABLE public.telemetry_streams (
 asset_urn text NOT NULL CHECK (asset_urn ~ '^(api|event)://'),
 source_name text NOT NULL,
 consumer text NOT NULL DEFAULT '',
 token_hash bytea UNIQUE CHECK (octet_length(token_hash)=32),
 continuous_since timestamptz,
 sampled_at timestamptz,
 PRIMARY KEY(asset_urn, source_name)
);

-- Disabling a token leaves the required stream in place, blocking the gate.
CREATE FUNCTION public.ss_record(digest bytea, kind text, hit boolean)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE
 stream public.telemetry_streams;
 observed timestamptz;
BEGIN
 SELECT * INTO stream FROM public.telemetry_streams
 WHERE token_hash=digest AND split_part(asset_urn,':',1)=kind FOR UPDATE;
 IF NOT FOUND THEN RETURN false; END IF;
 observed:=clock_timestamp();
 IF hit THEN
   INSERT INTO public.evidence(asset_urn,consumer,source,seen_at)
   VALUES(stream.asset_urn,stream.consumer,kind||':'||stream.source_name,observed);
 ELSE
   UPDATE public.telemetry_streams SET sampled_at=observed,
     continuous_since=CASE WHEN sampled_at IS NULL OR sampled_at > observed
      OR sampled_at < observed-interval '60 seconds' THEN observed ELSE continuous_since END
   WHERE token_hash=digest;
 END IF;
 RETURN true;
END;
$$;
REVOKE ALL ON FUNCTION public.ss_record(bytea,text,boolean) FROM PUBLIC;

CREATE VIEW public.ss_stream_coverage AS
 SELECT asset_urn,
 CASE WHEN bool_and(token_hash IS NOT NULL AND sampled_at IS NOT NULL AND sampled_at<=now())
 THEN min(sampled_at) END AS sampled_at,
 max(continuous_since) AS continuous_since
 FROM public.telemetry_streams GROUP BY asset_urn;
