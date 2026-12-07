-- Remove the loadtest mock rows. Safe to run multiple times.

BEGIN;

DELETE FROM gateway_routes WHERE model_alias = 'loadtest-mock';
DELETE FROM gateway_models WHERE alias = 'loadtest-mock';
DELETE FROM gateway_credentials WHERE id = '00000000-0000-0000-0000-000000000001'::uuid;
DELETE FROM gateway_providers WHERE slug = 'loadtest_mock';

COMMIT;
