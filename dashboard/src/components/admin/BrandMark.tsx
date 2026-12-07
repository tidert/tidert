import { appConfig } from "@/lib/appConfig";
import { cn } from "@/lib/utils";

/** The operator's logo from config.json, or the first letter of the name. */
export function BrandMark({ className }: { className?: string }) {
  const { name, logo_url } = appConfig().brand;
  if (logo_url) {
    return <img src={logo_url} alt={name} className={cn("h-8 w-8 rounded-md object-contain", className)} />;
  }
  return (
    <div
      aria-hidden
      className={cn(
        "grid h-8 w-8 place-items-center rounded-md bg-primary font-semibold text-primary-foreground",
        className,
      )}
    >
      {name.trim().charAt(0).toUpperCase() || "G"}
    </div>
  );
}
