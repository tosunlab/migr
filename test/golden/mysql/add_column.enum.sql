-- migr:statement 1
ALTER TABLE `users` ADD COLUMN `status` enum('active', 'banned') CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL DEFAULT 'active';
