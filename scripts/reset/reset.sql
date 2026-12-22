-- Demo reset: empties every table the services create, in whichever database this runs in.
-- demo-reset.sh runs it once per database (invoice, dispute, collections, notification), so
-- the list below is the union of the four services' tables and each database truncates the
-- ones it has. The migration bookkeeping table is never listed: the schema stays, only the data goes.
--
-- The dispute audit table is append-only through a row trigger on UPDATE and DELETE. TRUNCATE does not
-- fire row triggers, so a plain TRUNCATE empties it and the trigger stays in force.
-- The processed-ids tables (processed_events, processed_commands) and idempotency_keys are
-- cleared too, so the reseed is not mistaken for a replay.
DO $reset$
DECLARE
    wanted   text[] := ARRAY[
        'customers', 'invoices', 'invoice_lines', 'payments', 'credits', 'idempotency_keys',
        'disputes', 'dispute_notes', 'dispute_audit',
        'reminder_plans', 'reminders',
        'deliveries', 'processed_commands',
        'outbox', 'processed_events'
    ];
    present  text;
BEGIN
    SELECT string_agg(format('%I.%I', schemaname, tablename), ', ')
      INTO present
      FROM pg_tables
     WHERE schemaname = 'public' AND tablename = ANY (wanted);
    IF present IS NULL THEN
        RAISE EXCEPTION 'demo reset found none of the service tables; was the stack migrated?';
    END IF;
    EXECUTE 'TRUNCATE TABLE ' || present || ' RESTART IDENTITY CASCADE';
    RAISE NOTICE 'demo reset truncated: %', present;
END
$reset$;
