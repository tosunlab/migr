-- migr:statement 1
ALTER TABLE `users` ADD COLUMN `email_lower` varchar(255) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin GENERATED ALWAYS AS (lower(email)) VIRTUAL;
