-- +goose Up
-- Tag values are now stored in Unicode NFC. Clearing the stored mtime makes the next
-- scan re-read every file, which merges artists, albums and genres that differed only
-- in normalization (for example a precomposed "ż" and "z" plus a combining dot).
UPDATE track SET mtime = 0;

-- +goose Down
SELECT 1;
