import { useLayoutEffect, useRef, type ReactNode } from 'react'

export default function ExitDialog({ children, titleId, onClose, busy, wide }: {
  children: ReactNode
  titleId: string
  onClose: () => void
  busy?: boolean
  wide?: boolean
}) {
  const ref = useRef<HTMLDialogElement>(null)
  useLayoutEffect(() => {
    const element = ref.current
    element?.showModal()
    element?.querySelector<HTMLInputElement>('input:not(:disabled)')?.focus()
    return () => element?.close()
  }, [])
  return (
    <dialog ref={ref} aria-labelledby={titleId} className={wide ? 'exit-dialog logs' : 'exit-dialog'}
      onCancel={event => { event.preventDefault(); if (!busy) onClose() }}>
      {children}
    </dialog>
  )
}
