-- Precisão da série quando a desta ocorrência foi trocada só para ela (antecipar um lembrete de mês
-- para hoje, por exemplo): a próxima ocorrência volta a ela. Vazia: a série usa a precisão do lembrete.
ALTER TABLE lembretes ADD COLUMN precisao_da_serie TEXT;
