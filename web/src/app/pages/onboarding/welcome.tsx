import { ROUTES } from "@/utils/constants";
import { ArrowRight, HardDrive, Server, ServerCog } from "lucide-react";
import { Link } from "react-router-dom";
import mark from "@/assets/mark/black.png";
import { buttonVariants } from "@/components/ui/button";

export function WelcomePage({ hasConnections }: { hasConnections: boolean }) {
  return (
    <main className="grid min-h-dvh place-items-center bg-background px-5 py-12 text-foreground">
      <div className="w-full max-w-sm text-center">
        <img
          src={mark}
          alt=""
          className="mx-auto mb-6 size-12 object-contain"
        />
        <h1 className="text-4xl font-semibold tracking-tight">
          Welcome to FreeSync
        </h1>
        <p className="mt-3 text-base text-muted-foreground">
          Connect storage on this computer or work with shared drives.
        </p>

        <div className="mt-8 flex flex-col gap-3">
          <Link
            to={hasConnections ? ROUTES.storage : ROUTES.setup}
            className={buttonVariants({
              className: "min-h-12 justify-start gap-3 rounded-xl px-4",
            })}
          >
            <HardDrive aria-hidden="true" />
            {hasConnections ? "Open storage connections" : "Connect storage"}
            <ArrowRight aria-hidden="true" className="ms-auto" />
          </Link>
          <Link
            to={ROUTES.server}
            className={buttonVariants({
              variant: "outline",
              className: "min-h-12 justify-start gap-3 rounded-xl px-4",
            })}
          >
            <Server aria-hidden="true" />
            Join a workspace
            <ArrowRight aria-hidden="true" className="ms-auto" />
          </Link>
          <Link to={ROUTES.sharing} className={buttonVariants({
            variant: "outline",
            className: "min-h-12 justify-start gap-3 rounded-xl px-4",
          })}>
            <ServerCog aria-hidden="true" />
            Set up sharing
            <ArrowRight aria-hidden="true" className="ms-auto" />
          </Link>
          <Link to={ROUTES.storage} className="mt-2 text-sm underline underline-offset-4">Continue to FreeSync</Link>
        </div>
      </div>
    </main>
  );
}
