import { cn } from "@/lib/utils";

function initialsOf(name: string | null | undefined, email: string | null | undefined, id: string): string {
  const source = (name || "").trim();
  if (source) {
    const parts = source.split(/\s+/).filter(Boolean);
    const letters = parts.length > 1 ? parts[0][0] + parts[parts.length - 1][0] : parts[0].slice(0, 2);
    return letters.toUpperCase();
  }
  const local = (email || "").split("@")[0];
  if (local) return local.slice(0, 2).toUpperCase();
  return id.replace(/^usr_/, "").slice(0, 2).toUpperCase();
}

export function UserAvatar({
  name,
  email,
  id,
  size = "sm",
  className,
}: {
  name: string | null | undefined;
  email: string | null | undefined;
  id: string;
  size?: "sm" | "lg";
  className?: string;
}) {
  return (
    <span
      aria-hidden
      className={cn(
        "inline-flex shrink-0 select-none items-center justify-center rounded-full bg-primary/10 font-medium text-primary ring-1 ring-inset ring-primary/20",
        size === "lg" ? "h-11 w-11 text-sm" : "h-7 w-7 text-[11px]",
        className,
      )}
    >
      {initialsOf(name, email, id)}
    </span>
  );
}
