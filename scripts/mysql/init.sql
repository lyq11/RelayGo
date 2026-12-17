-- MySQL 8.4, native deployment on the same host. Run once as a DBA.
-- CREATE USER prints a generated password. Save it in your secret manager.
-- Re-running fails if this user exists. No tables or user data are dropped.
CREATE DATABASE IF NOT EXISTS relaygo CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE USER 'relaygo'@'localhost' IDENTIFIED BY RANDOM PASSWORD;
GRANT SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, INDEX, DROP, REFERENCES, CREATE TEMPORARY TABLES ON relaygo.* TO 'relaygo'@'localhost';
