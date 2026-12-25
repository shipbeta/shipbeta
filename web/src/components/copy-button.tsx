import { CheckIcon, CopyIcon } from "lucide-react"
import { useEffect, useState, type ComponentProps } from "react"
import { toast } from "sonner"
import { Button } from "@/components/ui/button"

export function CopyButton({ text, label = "Copy link", iconOnly, ...props }: { text: string; label?: string; iconOnly?: boolean } & ComponentProps<typeof Button>) {
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(false), 2000)
    return () => clearTimeout(timer)
  }, [copied])
  const Icon = copied ? CheckIcon : CopyIcon
  return (
    <Button
      type="button"
      {...props}
      aria-label={iconOnly ? (copied ? "Copied" : label) : undefined}
      onClick={() =>
        navigator.clipboard.writeText(text).then(
          () => setCopied(true),
          () => toast.error("Couldn't copy. Select the link and copy it yourself."),
        )
      }
    >
      <Icon />
      {!iconOnly && (copied ? "Copied" : label)}
    </Button>
  )
}
