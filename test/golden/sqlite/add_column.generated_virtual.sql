-- migr:statement 1
ALTER TABLE "users" ADD COLUMN "email_lower" varchar(255) GENERATED ALWAYS AS (lower(email)) VIRTUAL;
