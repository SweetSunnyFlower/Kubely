import { useState, type FormEvent, type ReactElement, type ReactNode } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import {
  Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle, DialogTrigger,
} from '@/components/ui/dialog'

export function PageHeader({ title, description, actions }: {
  title: string; description?: string; actions?: ReactNode
}) {
  return (
    <div className="mb-6 flex items-start justify-between gap-4">
      <div>
        <h1 className="text-xl font-semibold">{title}</h1>
        {description && <p className="mt-1 text-sm text-muted-foreground">{description}</p>}
      </div>
      <div className="flex gap-2">{actions}</div>
    </div>
  )
}

/** Dialog wrapping a form; closes and toasts on success, shows the error inline on failure. */
export function FormDialog({ trigger, title, submitLabel = '保存', onSubmit, children }: {
  trigger: ReactNode
  title: string
  submitLabel?: string
  onSubmit: () => Promise<void>
  children: ReactNode
}) {
  const [open, setOpen] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function handle(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await onSubmit()
      setOpen(false)
      toast.success('已保存')
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={(o) => { setOpen(o); setError('') }}>
      <DialogTrigger render={trigger as ReactElement} />
      <DialogContent className="sm:max-w-lg">
        <DialogHeader><DialogTitle>{title}</DialogTitle></DialogHeader>
        <form onSubmit={handle} className="grid gap-4">
          {children}
          {error && <p className="text-sm text-destructive">{error}</p>}
          <DialogFooter>
            <Button type="submit" disabled={busy}>{busy ? '提交中…' : submitLabel}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    <label className="grid gap-1.5 text-sm">
      <span className="font-medium">{label}</span>
      {children}
      {hint && <span className="text-xs text-muted-foreground">{hint}</span>}
    </label>
  )
}

export async function confirmDelete(what: string, fn: () => Promise<unknown>, done: () => void) {
  if (!window.confirm(`确定删除 ${what}？`)) return
  try {
    await fn()
    toast.success('已删除')
    done()
  } catch (e) {
    toast.error(e instanceof Error ? e.message : String(e))
  }
}
