import { useEffect, useState } from "react"
import { Plus } from "lucide-react"
import { Navigate, NavLink, Route, Routes, useLocation } from "react-router-dom"

import { NovaTarefa } from "@/paginas/NovaTarefa"
import { NovoRequisito } from "@/paginas/NovoRequisito"
import { Origens } from "@/paginas/Origens"
import { Requisito } from "@/paginas/Requisito"
import { Requisitos } from "@/paginas/Requisitos"
import { Sessao } from "@/paginas/Sessao"
import { Sessoes } from "@/paginas/Sessoes"
import { Componente } from "@/paginas/Componente"
import { Componentes } from "@/paginas/Componentes"
import { Assinatura } from "@/componentes/Logotipo"
import { Lembretes } from "@/paginas/Lembretes"
import { Template } from "@/paginas/Template"
import { Templates } from "@/paginas/Templates"
import { useLembretes, useOrganizacoes, useTemplates } from "@/api/cliente"
import { useOrganizacaoAtual } from "@/hooks/useOrganizacaoAtual"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Tarefa } from "@/paginas/Tarefa"
import { Tarefas } from "@/paginas/Tarefas"
import { horizonteDe, linhasDe, semOcorrenciasSeguintes } from "@/lib/centralDeLembretes"
import { cn } from "@/lib/utils"

const aba = ({ isActive }: { isActive: boolean }) =>
  cn("rounded-md px-3 py-1.5 text-sm", isActive ? "bg-muted font-medium" : "text-muted-foreground hover:text-foreground")

export default function App() {
  const templates = useTemplates()
  const devidos = (templates.data ?? []).filter((t) => t.devido).length
  // Só os vencidos, contados como na coluna Vencidos da central (as ocorrências vencidas de uma série
  // são uma linha); o que está na janela ainda vale e não conta. Vai também no título da aba.
  const agora = new Date()
  const lembretes = semOcorrenciasSeguintes(useLembretes().data ?? [], agora)
  const vencidos = linhasDe(lembretes.filter((l) => horizonteDe(l, agora) === "vencido"), agora).length
  useEffect(() => {
    document.title = vencidos > 0 ? `(${vencidos}) rex` : "rex"
  }, [vencidos])
  return (
    <div className="mx-auto max-w-4xl px-4 py-4">
      <nav className="mb-6 flex flex-wrap items-center gap-1 border-b pb-3">
        <NavLink to="/" className="mr-3 flex items-center" aria-label="rex">
          <Assinatura className="h-7 w-auto" />
        </NavLink>
        <NavLink to="/requisitos" className={aba}>
          Requisitos
        </NavLink>
        <NavLink to="/tarefas" end className={aba}>
          Tarefas
        </NavLink>
        <NavLink to="/lembretes" className={aba}>
          Lembretes
          {vencidos > 0 && (
            <span className="ml-1.5 rounded-full bg-tom-perigo px-1.5 text-tom-perigo-fg text-xs font-medium" title={`${vencidos} vencidos`}>
              {vencidos}
            </span>
          )}
        </NavLink>
        <NavLink to="/sessoes" className={aba}>
          Sessões
        </NavLink>
        <MenuMais devidos={devidos} />
        <EscolherOrganizacao />
      </nav>
      <Routes>
        <Route path="/" element={<Navigate to="/requisitos" replace />} />
        <Route path="/tarefas" element={<Tarefas />} />
        <Route path="/tarefas/nova" element={<NovaTarefa />} />
        <Route path="/tarefas/:id" element={<Tarefa />} />
        <Route path="/requisitos" element={<Requisitos />} />
        <Route path="/requisitos/novo" element={<NovoRequisito />} />
        <Route path="/requisitos/:id" element={<Requisito />} />
        <Route path="/origens" element={<Origens />} />
        <Route path="/templates" element={<Templates />} />
        <Route path="/templates/:id" element={<Template />} />
        <Route path="/lembretes" element={<Lembretes />} />
        <Route path="/lembretes/:id" element={<Lembretes />} />
        <Route path="/componentes" element={<Componentes />} />
        <Route path="/componentes/:id" element={<Componente />} />
        <Route path="/sessoes" element={<Sessoes />} />
        <Route path="/sessoes/:id" element={<Sessao />} />
      </Routes>
    </div>
  )
}

// Telas de cadastro, usadas de vez em quando: ficam atrás do "+" para não ocupar a navbar.
function MenuMais({ devidos }: { devidos: number }) {
  const [aberto, setAberto] = useState(false)
  const { pathname } = useLocation()
  const ativo = ["/templates", "/componentes", "/origens"].some((r) => pathname.startsWith(r))
  const item = ({ isActive }: { isActive: boolean }) =>
    cn("flex items-center rounded-md px-3 py-1.5 text-sm", isActive ? "bg-muted font-medium" : "text-muted-foreground hover:bg-muted hover:text-foreground")
  return (
    <Popover open={aberto} onOpenChange={setAberto}>
      <PopoverTrigger
        aria-label="Mais telas"
        title="Tarefas Pré-moldadas, Componentes, Origens"
        className={cn("relative rounded-md px-2 py-1.5", ativo ? "bg-muted text-foreground" : "text-muted-foreground hover:text-foreground")}
      >
        <Plus className="h-4 w-4" />
        {devidos > 0 && (
          <span className="absolute -top-0.5 -right-0.5 h-2 w-2 rounded-full bg-tom-atencao" title={`${devidos} pré-moldadas devidas agora`} />
        )}
      </PopoverTrigger>
      <PopoverContent align="start" className="flex w-56 flex-col gap-0.5 p-1">
        <NavLink to="/templates" className={item} onClick={() => setAberto(false)}>
          Tarefas Pré-moldadas
          {devidos > 0 && (
            <span className="ml-auto rounded-full bg-tom-atencao px-1.5 text-tom-atencao-fg text-xs font-medium" title={`${devidos} devidas agora`}>
              {devidos}
            </span>
          )}
        </NavLink>
        <NavLink to="/componentes" className={item} onClick={() => setAberto(false)}>
          Componentes
        </NavLink>
        <NavLink to="/origens" className={item} onClick={() => setAberto(false)}>
          Origens
        </NavLink>
      </PopoverContent>
    </Popover>
  )
}

// Escolha global: com uma organização, todas as telas mostram só o que é dela (bom para compartilhar a tela).
function EscolherOrganizacao() {
  const { organizacao, escolher } = useOrganizacaoAtual()
  const organizacoes = useOrganizacoes()
  const comZero = (organizacoes.data ?? []).filter((o) => o.zero || o.nome === organizacao)
  return (
    <Select value={organizacao || "_todas"} onValueChange={(v) => escolher(v === "_todas" ? "" : v)}>
      <SelectTrigger className={cn("ml-auto h-8 w-auto gap-2", organizacao && "border-primary font-medium")}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent align="end">
        <SelectItem value="_todas">Todas as organizações</SelectItem>
        {(comZero.length > 0 ? comZero : organizacoes.data ?? []).map((o) => (
          <SelectItem key={o.nome} value={o.nome}>
            {o.nome}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
