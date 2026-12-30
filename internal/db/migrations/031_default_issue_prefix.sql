-- Migration 031: New keys now use the saved prefix; keep SO for everyone who still has the old default
UPDATE settings SET value = 'SO' WHERE key = 'issue_prefix' AND value = 'ME';
