-- 027_baseline_links.sql
--
-- Links from the baseline tables to tables later migrations create.
-- Each one is added once, only when missing.

DO $link$
BEGIN
IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'gateway_credentials_category_fkey') THEN
ALTER TABLE ONLY public.gateway_credentials
    ADD CONSTRAINT gateway_credentials_category_fkey FOREIGN KEY (category) REFERENCES public.gateway_credential_categories(slug) ON UPDATE CASCADE ON DELETE SET NULL;
END IF;
END
$link$;
