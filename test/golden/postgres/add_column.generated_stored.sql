-- migr:statement 1
ALTER TABLE "users" ADD COLUMN "email_domain" varchar(255) GENERATED ALWAYS AS (lower(email)) STORED;
