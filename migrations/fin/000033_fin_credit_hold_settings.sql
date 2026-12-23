-- IDP-Cargo FIN (V2.177) / PostgreSQL 16. Run only as the migrator role, never at service start. The automatic credit
-- hold (V2.176) reads two settings of FIN instead of fixed rules (验收标准_阶段10_收尾余项.md 七): fin.F10, whether a
-- debtor over its limit is held (HOLD, the default; DO_NOT_HOLD), and fin.F11, after how many days past due a debit
-- note holds its debtor (AFTER_7_DAYS, AFTER_15_DAYS, AFTER_30_DAYS the default, AFTER_45_DAYS, AFTER_60_DAYS,
-- AFTER_90_DAYS, DO_NOT_HOLD), each from strict to loose. As 000017 says, a value or item added later comes with a
-- migration that replaces settings_rank and settings_default_rank; settings_looser_when_higher is unchanged (neither
-- item has a parameter). The two functions below are 000017's with the two items' rows added and nothing else changed;
-- the check settings_entry_value_known reads settings_rank, so the entries already stored keep their ranks. No table and
-- no row changes.

CREATE OR REPLACE FUNCTION cargo_fin.settings_rank(item text, value text) RETURNS integer LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.r FROM (VALUES
    ('fin.F1', 'NOT_ALLOWED', 0), ('fin.F1', 'NOT_ABOVE_THRESHOLD', 1), ('fin.F1', 'UNRESTRICTED', 2),
    ('fin.F2', 'SUBMITTER_AND_PREVIEWER', 0), ('fin.F2', 'SUBMITTER_ONLY', 1),
    ('fin.F3', 'EVERY_ATTRIBUTION', 0), ('fin.F3', 'ONLY_WHEN_AMOUNT_MOVES', 1),
    ('fin.F4', 'ALL_PREVIEWED', 0), ('fin.F4', 'ONE_STEP_WITHOUT_OPENED_OR_LEFT', 1),
    ('fin.F6', 'SEPARATE', 0), ('fin.F6', 'INCLUDED_MARKED', 1),
    ('fin.F7', 'BLOCKS', 0), ('fin.F7', 'DOES_NOT_BLOCK', 1),
    ('fin.F8', 'REJECT_WITH_DEFAULT', 0), ('fin.F8', 'DEFAULT_TO_REMAINING', 1),
    ('fin.F9', 'RECONFIRM', 0), ('fin.F9', 'KEEP_RATIO', 1), ('fin.F9', 'KEEP_AMOUNT', 2),
    ('fin.F10', 'HOLD', 0), ('fin.F10', 'DO_NOT_HOLD', 1),
    ('fin.F11', 'AFTER_7_DAYS', 0), ('fin.F11', 'AFTER_15_DAYS', 1), ('fin.F11', 'AFTER_30_DAYS', 2), ('fin.F11', 'AFTER_45_DAYS', 3),
    ('fin.F11', 'AFTER_60_DAYS', 4), ('fin.F11', 'AFTER_90_DAYS', 5), ('fin.F11', 'DO_NOT_HOLD', 6)) AS v(i, x, r)
  WHERE v.i = item AND v.x = value
$fn$;

CREATE OR REPLACE FUNCTION cargo_fin.settings_default_rank(item text) RETURNS integer LANGUAGE sql IMMUTABLE AS $fn$
  SELECT v.r FROM (VALUES ('fin.F1', 0), ('fin.F2', 1), ('fin.F3', 0), ('fin.F4', 0), ('fin.F6', 0), ('fin.F7', 1), ('fin.F8', 0), ('fin.F9', 2),
    ('fin.F10', 0), ('fin.F11', 2))
    AS v(i, r) WHERE v.i = item
$fn$;
