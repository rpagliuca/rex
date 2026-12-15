import { useState } from "react"

import {
  type StatusTarefa,
  type Tarefa,
  useAlterarTarefa,
  useLancarAgente,
  useOpcoesDoLancador,
} from "@/api/cliente"
import { CamposDoLancamento, ErroDoLancamento, recursosDaRecusa, useCamposDoLancamento } from "@/componentes/CamposDoLancamento"
import { StatusDaTarefa, nomesStatusTarefa } from "@/componentes/rotulos"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog"
import { Label } from "@/components/ui/label"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"

const todos = Object.keys(nomesStatusTarefa) as StatusTarefa[]

// Status atual e o botão que abre a tela de mudança. Entrar em andamento sobe um agente (com
// modelo, esforço e instrução de reabertura); sair de em andamento faz o agente vivo encerrar.
export function AlterarStatus({ tarefa }: { tarefa: Tarefa }) {
  const [aberto, setAberto] = useState(false)
  return (
    <div className="flex flex-wrap items-center gap-2">
      <StatusDaTarefa status={tarefa.status} />
      <Dialog open={aberto} onOpenChange={setAberto}>
        <DialogTrigger asChild>
          <Button size="sm" variant="outline">
            Alterar status
          </Button>
        </DialogTrigger>
        <DialogContent className="max-h-[90vh] overflow-y-auto">
          {aberto && <TelaDeStatus tarefa={tarefa} fechar={() => setAberto(false)} />}
        </DialogContent>
      </Dialog>
    </div>
  )
}

function TelaDeStatus({ tarefa, fechar }: { tarefa: Tarefa; fechar: () => void }) {
  const alterar = useAlterarTarefa(tarefa.id)
  const lancar = useLancarAgente(tarefa.id)
  const opcoes = useOpcoesDoLancador().data
  const [destino, setDestino] = useState<StatusTarefa>(tarefa.status)
  const campos = useCamposDoLancamento(opcoes)

  const comAgente = !!tarefa.sessao_ativa
  // Sobe agente: indo para em andamento (ou já nela, sem agente) e com lançador.
  const iniciar = destino === "em_andamento" && !comAgente && !!opcoes
  const parar = tarefa.status === "em_andamento" && destino !== "em_andamento" && comAgente
  const nada = destino === tarefa.status && !iniciar
  const erro = alterar.error ?? lancar.error
  // Recusa por falta de memória: mostra a medição e deixa abrir assim mesmo.
  const poucaMemoria = recursosDaRecusa(lancar.error)

  const confirmar = (forcar = false) => {
    if (iniciar) {
      lancar.mutate(campos.pedido(forcar), { onSuccess: fechar })
    } else {
      alterar.mutate({ status: destino }, { onSuccess: fechar })
    }
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>Alterar status</DialogTitle>
        <DialogDescription>{tarefa.titulo}</DialogDescription>
      </DialogHeader>

      <RadioGroup value={destino} onValueChange={(v) => setDestino(v as StatusTarefa)} className="gap-1">
        {todos.map((s) => (
          <Label key={s} className="flex cursor-pointer items-center gap-3 rounded-md px-2 py-2 font-normal hover:bg-muted">
            <RadioGroupItem value={s} />
            <span className="flex-1">{nomesStatusTarefa[s]}</span>
            {s === tarefa.status && <span className="text-muted-foreground text-xs">atual</span>}
          </Label>
        ))}
      </RadioGroup>

      {iniciar && opcoes && (
        <div className="space-y-3 rounded-md border p-3">
          <p className="text-sm">Um agente sobe para trabalhar nesta tarefa.</p>
          <CamposDoLancamento campos={campos} opcoes={opcoes} />
        </div>
      )}
      {parar && (
        <p className="rounded-md border border-destructive/40 p-3 text-sm">
          O agente da sessão {tarefa.sessao_ativa} vai parar o que está fazendo, encerrar a sessão com um resumo e fechar o
          próprio tmux.
        </p>
      )}
      <ErroDoLancamento erro={erro} />

      <DialogFooter>
        <Button variant="ghost" onClick={fechar}>
          Cancelar
        </Button>
        {poucaMemoria && iniciar && (
          <Button variant="destructive" disabled={lancar.isPending} onClick={() => confirmar(true)}>
            Abrir assim mesmo
          </Button>
        )}
        <Button
          variant={parar ? "destructive" : "default"}
          disabled={nada || alterar.isPending || lancar.isPending}
          onClick={() => confirmar()}
        >
          {iniciar ? "Iniciar agente" : parar ? "Parar agente e alterar" : "Alterar"}
        </Button>
      </DialogFooter>
    </>
  )
}
