import { useState } from "react"
import { Link } from "react-router-dom"

import { type Lembrete, type OpcoesDeLancamento, useIniciarSessaoDoLembrete, useOpcoesDoLancador, useTarefa } from "@/api/cliente"
import { CamposDoLancamento, ErroDoLancamento, recursosDaRecusa, useCamposDoLancamento } from "@/componentes/CamposDoLancamento"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog"

// Botão do lembrete aberto que o leva a um agente. Se a tarefa dele já tem sessão ativa, o contexto vai
// para ela ("Enviar à sessão"); senão sobe um agente, na tarefa ligada ou numa criada a partir do
// lembrete ("Iniciar sessão"). O lembrete continua aberto: o agente sugere depois confirmá-lo ou não.
export function SessaoDoLembrete({ lembrete, desligado }: { lembrete: Lembrete; desligado?: boolean }) {
  const opcoes = useOpcoesDoLancador().data
  const tarefa = useTarefa(lembrete.tarefa ?? "", !!lembrete.tarefa).data
  const [aberto, setAberto] = useState(false)
  const sessao = tarefa?.sessao_ativa
  if (!opcoes || (lembrete.tarefa && !tarefa)) return null
  return (
    <Dialog open={aberto} onOpenChange={setAberto}>
      <DialogTrigger asChild>
        <Button size="sm" variant="outline" disabled={desligado} title={sessao ? `Envia o lembrete à sessão ${sessao}` : undefined}>
          {sessao ? "Enviar à sessão" : "Iniciar sessão"}
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[90vh] overflow-y-auto">
        {aberto && <TelaDaSessao lembrete={lembrete} sessao={sessao} opcoes={opcoes} fechar={() => setAberto(false)} />}
      </DialogContent>
    </Dialog>
  )
}

function TelaDaSessao({
  lembrete,
  sessao,
  opcoes,
  fechar,
}: {
  lembrete: Lembrete
  sessao?: string
  opcoes: OpcoesDeLancamento
  fechar: () => void
}) {
  const levar = useIniciarSessaoDoLembrete(lembrete.id)
  const campos = useCamposDoLancamento(opcoes)
  const poucaMemoria = recursosDaRecusa(levar.error)
  const confirmar = (forcar = false) => levar.mutate(campos.pedido(forcar), { onSuccess: fechar })
  const titulo = lembrete.curto ?? lembrete.texto.split("\n")[0]
  return (
    <>
      <DialogHeader>
        <DialogTitle>{sessao ? "Enviar à sessão" : "Iniciar sessão de trabalho"}</DialogTitle>
        <DialogDescription>{titulo}</DialogDescription>
      </DialogHeader>
      <div className="space-y-3 rounded-md border p-3">
        <p className="text-sm">
          {sessao ? (
            <>
              A tarefa{" "}
              <Link to={`/tarefas/${lembrete.tarefa}`} className="underline">
                {lembrete.tarefa}
              </Link>{" "}
              já tem a sessão {sessao}: o contexto do lembrete vai para o agente dela.
            </>
          ) : lembrete.tarefa ? (
            <>
              Um agente sobe na tarefa{" "}
              <Link to={`/tarefas/${lembrete.tarefa}`} className="underline">
                {lembrete.tarefa}
              </Link>{" "}
              com o contexto do lembrete.
            </>
          ) : (
            "Uma tarefa nova é criada com o texto, a organização e o requisito do lembrete, e um agente sobe nela."
          )}{" "}
          O lembrete continua aberto; ao entregar, o agente sugere confirmá-lo ou deixá-lo aberto.
        </p>
        <CamposDoLancamento
          campos={campos}
          opcoes={opcoes}
          soInstrucao={!!sessao}
          rotuloDaInstrucao="Instrução adicional (opcional)"
          dicaDaInstrucao="O texto, a janela, a tarefa e o requisito do lembrete já vão junto."
        />
      </div>
      <ErroDoLancamento erro={levar.error} />
      <DialogFooter>
        <Button variant="ghost" onClick={fechar}>
          Cancelar
        </Button>
        {poucaMemoria && (
          <Button variant="destructive" disabled={levar.isPending} onClick={() => confirmar(true)}>
            Abrir assim mesmo
          </Button>
        )}
        <Button disabled={levar.isPending} onClick={() => confirmar()}>
          {sessao ? "Enviar" : "Iniciar agente"}
        </Button>
      </DialogFooter>
    </>
  )
}
