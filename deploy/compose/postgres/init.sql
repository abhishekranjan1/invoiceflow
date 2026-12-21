-- One database per service, each owned by its own login role. No shared databases.
-- Passwords come from the container environment through psql variables (psql 15+).
\getenv invoice_pw INVOICE_DB_PASSWORD
\getenv dispute_pw DISPUTE_DB_PASSWORD
\getenv collections_pw COLLECTIONS_DB_PASSWORD
\getenv notification_pw NOTIFICATION_DB_PASSWORD

CREATE ROLE invoice LOGIN PASSWORD :'invoice_pw';
CREATE ROLE dispute LOGIN PASSWORD :'dispute_pw';
CREATE ROLE collections LOGIN PASSWORD :'collections_pw';
CREATE ROLE notification LOGIN PASSWORD :'notification_pw';

CREATE DATABASE invoice OWNER invoice;
CREATE DATABASE dispute OWNER dispute;
CREATE DATABASE collections OWNER collections;
CREATE DATABASE notification OWNER notification;

-- Keep each database closed to the other services' roles.
REVOKE CONNECT ON DATABASE invoice FROM PUBLIC;
REVOKE CONNECT ON DATABASE dispute FROM PUBLIC;
REVOKE CONNECT ON DATABASE collections FROM PUBLIC;
REVOKE CONNECT ON DATABASE notification FROM PUBLIC;
