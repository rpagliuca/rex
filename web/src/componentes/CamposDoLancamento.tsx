import { useState } from "react"

import { ErroDaApi, type OpcoesDeLancamento, type PedidoDeLancamento } from "@/api/cliente"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"

const PADRAO = "padrao"

// Estado dos campos de um lançamento de agente (instrução, nome, modelo, esforço) e o pedido que sai dele.
export function useCamposDoLancamento(opcoes: OpcoesDeLancamento | null | undefined) {
  const [instrucao, setInstrucao] = useState("")
  const [nome, setNome] = useState("")
  const [modelo, setModelo] = useState(opcoes?.modelo_padrao ?? "")
  const [esforco, setEsforco] = useState(opcoes?.esforco_padrao ?? PADRAO)
  const pedido = (forcar = false): PedidoDeLancamento => ({
    instrucao: instrucao.trim() || undefined,
    nome: nome.trim() || undefined,
    modelo: modelo || undefined,
    esforco: esforco === PADRAO ? undefined : esforco,
    forcar: forcar || undefined,
  })
  return { instrucao, setInstrucao, nome, setNome, modelo, setModelo, esforco, setEsforco, pedido }
}

type Campos = ReturnType<typeof useCamposDoLancamento>

export function CamposDoLancamento({
  campos,
  opcoes,
  rotuloDaInstrucao = "Instrução adicional de reabertura (opcional)",
  dicaDaInstrucao = "O que mudou ou o que fazer agora. O resto o agente lê da tarefa e das sessões anteriores.",
  soInstrucao = false,
}: {
  campos: Campos
  opcoes: OpcoesDeLancamento
  rotuloDaInstrucao?: string
  dicaDaInstrucao?: string
  soInstrucao?: boolean
}) {
  return (
    <>
      <div className="space-y-1.5">
        <Label htmlFor="instrucao">{rotuloDaInstrucao}</Label>
        <Textarea
          id="instrucao"
          rows={4}
          placeholder={dicaDaInstrucao}
          value={campos.instrucao}
          onChange={(e) => campos.setInstrucao(e.target.value)}
        />
      </div>
      {!soInstrucao && (
        <>
          <div className="space-y-1.5">
            <Label htmlFor="nome">Nome do agente (opcional)</Label>
            <Input
              id="nome"
              placeholder="O assunto em poucas palavras, como dados-privado-joao. Sem ele, sai do título."
              value={campos.nome}
              onChange={(e) => campos.setNome(e.target.value)}
            />
          </div>
          <div className="flex flex-wrap gap-3">
            <div className="space-y-1.5">
              <Label>Modelo</Label>
              <Select value={campos.modelo} onValueChange={campos.setModelo}>
                <SelectTrigger className="w-52">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {opcoes.modelos.map((m) => (
                    <SelectItem key={m} value={m}>
                      {m}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1.5">
              <Label>Esforço</Label>
              <Select value={campos.esforco} onValueChange={campos.setEsforco}>
                <SelectTrigger className="w-36">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {!opcoes.esforco_padrao && <SelectItem value={PADRAO}>Padrão do agente</SelectItem>}
                  {(opcoes.esforcos ?? []).map((e) => (
                    <SelectItem key={e} value={e}>
                      {e}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
        </>
      )}
    </>
  )
}

// Recusa por falta de memória: a medição, para decidir abrir assim mesmo.
export const recursosDaRecusa = (erro: Error | null) => (erro instanceof ErroDaApi ? erro.recursos : undefined)

export function ErroDoLancamento({ erro }: { erro: Error | null }) {
  const poucaMemoria = recursosDaRecusa(erro)
  if (poucaMemoria)
    return (
      <div className="space-y-2 rounded-md border border-destructive/40 p-3 text-sm">
        <p className="font-medium text-destructive">Pouca memória para subir mais um agente.</p>
        <p className="whitespace-pre-line">{poucaMemoria.resumo}</p>
        <p className="text-muted-foreground">
          Sem swap, estourar a memória faz o sistema matar um processo. Libere memória ou abra assim mesmo.
        </p>
      </div>
    )
  return erro ? <p className="text-destructive text-sm">{erro.message}</p> : null
}
