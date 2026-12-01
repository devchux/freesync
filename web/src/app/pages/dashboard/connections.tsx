import { Plus } from "lucide-react";
import { ROUTES } from "@/utils/constants";
import { ArrowLeft } from "lucide-react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { buttonVariants } from "@/components/ui/button";
import { StatusMessage } from "@/components/ui/status";
import type { SavedConnection } from "@/features/dashboard/types";
import { BrowseConnection } from "@/features/dashboard/components/browse";
import { ConnectionForm } from "@/features/dashboard/components/connection";
import { ConnectionMounts } from "@/features/dashboard/components/mounts";

export function StorageConnectionsPage({
  connections,
}: {
  connections: SavedConnection[];
}) {
  return (
    <section className="grid gap-5">
      <header className="dashboard-heading">
        <div>
          <h1>Storage</h1>
          <p>Browse or mount your connected buckets and other storage.</p>
        </div>
        <Link to={ROUTES.addStorage} className={buttonVariants()}>
          <Plus aria-hidden="true" data-icon="inline-start" />
          Add storage
        </Link>
      </header>
      {connections.length > 0 ? (
        <ConnectionMounts connections={connections} />
      ) : (
        <StatusMessage title="No storage connections">
          Add storage to browse or mount your files.
        </StatusMessage>
      )}
    </section>
  );
}

export function AddStorageConnectionPage() {
  const navigate = useNavigate();

  return (
    <section className="grid w-full max-w-2xl gap-5">
      <Link
        to={ROUTES.storage}
        className={buttonVariants({
          variant: "outline",
          className: "justify-self-start",
        })}
      >
        <ArrowLeft aria-hidden="true" data-icon="inline-start" />
        Back to Storage
      </Link>
      <header className="dashboard-heading">
        <h1>Add a storage connection</h1>
      </header>
      <ConnectionForm
        onSaved={() => void navigate(ROUTES.storage, { replace: true })}
      />
    </section>
  );
}

export function StorageFilesPage({
  connections,
}: {
  connections: SavedConnection[];
}) {
  const { connection: id } = useParams();
  const connection = connections.find((item) => item.id === id);
  return (
    <div className="grid min-w-0 gap-4">
      <Link
        to={ROUTES.storage}
        className={buttonVariants({
          variant: "ghost",
          className: "justify-self-start",
        })}
      >
        <ArrowLeft aria-hidden="true" data-icon="inline-start" />
        Back to Storage
      </Link>
      {connection ? (
        <BrowseConnection key={connection.id} connection={connection} />
      ) : (
        <StatusMessage error title="Storage connection unavailable">
          Open Storage and choose a saved connection.
        </StatusMessage>
      )}
    </div>
  );
}
