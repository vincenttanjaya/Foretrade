-- Where a strategy read from a pasted chart script came from: the script's
-- language, title, author and licence line, and what the rules carry over or
-- leave out (contract StrategyImport). Never the script itself. Null for every
-- other strategy; shown to the owner only.
alter table strategies add column imported jsonb;
