import { useMutation } from "@tanstack/react-query"
import type { ReactNode } from "react"
import { FormError } from "@/components/form"
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"

type Props = { title: string; children: ReactNode; action: string; onConfirm: () => Promise<unknown>; onClose: () => void }

/** Asks before something that can't be undone. Stays open if it fails, to show why. */
export function Confirm({ title, children, action, onConfirm, onClose }: Props) {
  const run = useMutation({ mutationFn: onConfirm, onSuccess: onClose })
  return (
    <AlertDialog open onOpenChange={(open) => !open && onClose()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{children}</AlertDialogDescription>
        </AlertDialogHeader>
        <FormError error={run.error} />
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <Button variant="destructive" disabled={run.isPending} onClick={() => run.mutate()}>
            {action}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
