-- The mock provider keeps its idempotency records in its own database,
-- separate from the application database (scc).
CREATE DATABASE provider OWNER scc;
