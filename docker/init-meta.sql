-- Initialize DIMS Meta Database Only
-- This is the ONLY database created at startup
-- Other tenant databases are created dynamically via API onboarding

CREATE DATABASE dims_meta 
  ENCODING 'UTF8' 
  LC_COLLATE 'en_US.UTF-8' 
  LC_CTYPE 'en_US.UTF-8';

-- Connect to meta database and enable extensions
\c dims_meta

CREATE EXTENSION IF NOT EXISTS "uuid-ossp";
CREATE EXTENSION IF NOT EXISTS "pgcrypto";

-- Grant permissions
GRANT ALL PRIVILEGES ON DATABASE dims_meta TO dims_user;
GRANT ALL PRIVILEGES ON SCHEMA public TO dims_user;
