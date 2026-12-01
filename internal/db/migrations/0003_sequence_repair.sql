-- OmegaForm — مهاجرت ۰۰۰۳
-- ترمیم توالی‌ها (sequences).
--
-- چرا لازم است؟ اگر دیتابیس از نسخه پشتیبان بازیابی شود یا داده‌ای با شناسه
-- دستی درج شده باشد، شمارنده BIGSERIAL از حداکثر شناسه عقب می‌ماند و اولین
-- درج بعدی با خطای «duplicate key value violates unique constraint» شکست
-- می‌خورد. این مهاجرت یک‌بار همه توالی‌ها را هم‌تراز می‌کند و بی‌اثر است اگر
-- از قبل درست باشند.

DO $$
DECLARE
    r      RECORD;
    max_id BIGINT;
BEGIN
    FOR r IN
        SELECT c.table_name,
               c.column_name,
               pg_get_serial_sequence(quote_ident(c.table_name), c.column_name) AS seq
          FROM information_schema.columns c
         WHERE c.table_schema = 'public'
           AND pg_get_serial_sequence(quote_ident(c.table_name), c.column_name) IS NOT NULL
    LOOP
        EXECUTE format('SELECT COALESCE(MAX(%I), 0) FROM %I', r.column_name, r.table_name)
           INTO max_id;
        IF max_id > 0 THEN
            PERFORM setval(r.seq, max_id, true);
        END IF;
    END LOOP;
END $$;
