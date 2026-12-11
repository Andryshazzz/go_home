ALTER TABLE users
    DROP CONSTRAINT IF EXISTS users_balance_non_negative,
    DROP COLUMN IF EXISTS balance;