-- Initialize DIMS Unified Database
-- This database contains all tenant data with row-level isolation via tenant_id

CREATE DATABASE dims_main
  ENCODING 'UTF8'
  LC_COLLATE 'en_US.utf8'
  LC_CTYPE 'en_US.utf8'
  TEMPLATE template0;

-- Connect to database and enable extensions
\c dims_main

CREATE EXTENSION IF NOT EXISTS "uuid-ossp";
CREATE EXTENSION IF NOT EXISTS "pgcrypto";

-- Grant permissions
GRANT ALL PRIVILEGES ON DATABASE dims_main TO dims_user;
GRANT ALL PRIVILEGES ON SCHEMA public TO dims_user;
