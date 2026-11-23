-- Initialize 360IQ Unified Database
-- This database contains all tenant data with row-level isolation via tenant_id

CREATE DATABASE "360iq"
  ENCODING 'UTF8'
  LC_COLLATE 'en_US.utf8'
  LC_CTYPE 'en_US.utf8'
  TEMPLATE template0;

-- Connect to database and enable extensions
\c "360iq"

CREATE EXTENSION IF NOT EXISTS "uuid-ossp";
CREATE EXTENSION IF NOT EXISTS "pgcrypto";

-- Grant permissions
GRANT ALL PRIVILEGES ON DATABASE "360iq" TO "360iq_user";
GRANT ALL PRIVILEGES ON SCHEMA public TO "360iq_user";
