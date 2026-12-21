-- Regras contínuas da tarefa: texto curto que o agente lançado para ela recebe a cada mensagem e
-- depois de cada compactação do chat (hook do lançador, comando rex regras), acima do chat.
ALTER TABLE tarefas ADD COLUMN regras TEXT NOT NULL DEFAULT '';
