import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Ellipsis } from "lucide-react";
import { useState, type ReactNode } from "react";
import { isAxiosError } from "axios";
import { Link } from "react-router-dom";
import { Button, buttonVariants } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@/components/ui/popover";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { StatusMessage } from "@/components/ui/status";
import { api } from "@/lib/axios";
import { LOCAL_API, ROUTES } from "@/utils/constants";

const activityURL = `${LOCAL_API}/activity`;
const activityKey = ["local", "activity"];

const stateLabels = {
  running: "Running",
  ready: "Succeeded, waiting for files to close",
  publishing: "Uploading",
  completed: "Cloud sync complete",
  failed: "Failed",
  stopped: "Stopped",
  "needs attention": "Needs attention",
};

type ActivityItem = {
  id: string;
  folder: string;
  program: string;
  state: keyof typeof stateLabels;
  message?: string;
  updated: string;
  canDelete: boolean;
  terminal?: boolean;
};

type RecoveredDraft = { id: string; key: string; size: number; saved: string };
type SyncIssue = { id: string; key: string; conflict: boolean };
type Activity = { available: boolean; items: ActivityItem[]; drafts: RecoveredDraft[]; issues?: SyncIssue[] };
type Action = "stop" | "restart" | "delete";

function errorText(error: unknown) {
  if (isAxiosError(error) && typeof error.response?.data === "string") {
    return error.response.data.trim();
  }
  return "Try again.";
}

export function ActivityPage() {
  const client = useQueryClient();
  const activity = useQuery({
    queryKey: activityKey,
    queryFn: async ({ signal }) => (await api.get<Activity>(activityURL, { signal })).data,
    refetchInterval: 1500,
  });
  const refresh = () => client.invalidateQueries({ queryKey: activityKey });
  const change = useMutation({
    mutationFn: async ({ id, action }: { id: string; action: Action }) => {
      await api.post(`${activityURL}/${encodeURIComponent(id)}/${action}`);
    },
    onSuccess: refresh,
  });

  const issues = activity.data?.issues ?? [];

  return (
    <div className="grid gap-6">
      {activity.isError && <StatusMessage error title="Couldn’t load activity" />}
      {activity.isPending && <StatusMessage loading title="Loading activity…" />}
      {activity.data && !activity.data.available && (
        <StatusMessage title="Mount a writable drive to view activity">
          <Link className="underline" to={ROUTES.storage}>Open storage connections</Link>
        </StatusMessage>
      )}
      {activity.data?.available && (
        <>
          {change.isError && <StatusMessage error title="Couldn’t update the operation">{errorText(change.error)}</StatusMessage>}
          {activity.data.items.length === 0 && activity.data.drafts.length === 0 && issues.length === 0 ? (
            <StatusMessage title="No activity yet" />
          ) : (
            <Table aria-label="Drive activity">
              <TableHeader>
                <TableRow>
                  <TableHead scope="col">Activity</TableHead>
                  <TableHead scope="col">Status</TableHead>
                  <TableHead scope="col">Updated</TableHead>
                  <TableHead scope="col" className="w-px"><span className="sr-only">Actions</span></TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {issues.map((issue) => (
                  <TableRow key={issue.id}>
                    <TableCell className="min-w-40 break-all whitespace-normal font-medium">{issue.key}</TableCell>
                    <TableCell className="min-w-36 whitespace-normal">
                      {issue.conflict ? "Cloud revision conflict" : "Sync needs attention"}
                      <p className="text-muted-foreground">The local change is still staged.</p>
                    </TableCell>
                    <TableCell />
                    <TableCell />
                  </TableRow>
                ))}
                {activity.data.items.map((item) => {
                  const canStop = item.state === "running" && !item.terminal;
                  const canRestart = !item.terminal && (item.state === "failed" || item.state === "stopped");
                  return (
                    <TableRow key={item.id}>
                      <TableCell className="min-w-40 whitespace-normal">
                        <p className="break-all font-medium">{item.program}</p>
                        <p className="break-all text-muted-foreground">{item.folder === "." ? "Drive root" : item.folder}</p>
                      </TableCell>
                      <TableCell className="min-w-36 whitespace-normal">
                        {item.terminal && item.state === "running" ? "Running in terminal · Uploads paused" : stateLabels[item.state]}
                        {item.message && <p className="break-words text-muted-foreground">{item.message}</p>}
                        {canRestart && !item.canDelete && (
                          <p className="text-muted-foreground">Wait for queued changes before deleting this record.</p>
                        )}
                      </TableCell>
                      <TableCell><time dateTime={item.updated}>{new Date(item.updated).toLocaleString()}</time></TableCell>
                      <TableCell className="text-right">
                        {(canStop || canRestart || item.canDelete) && (
                          <ActivityActions label={item.program} disabled={change.isPending}>
                            {(close) => {
                              function choose(action: Action) {
                                close();
                                change.mutate({ id: item.id, action });
                              }

                              return (
                                <>
                                  {canStop && <Button variant="ghost" className="justify-start" onClick={() => choose("stop")}>Stop</Button>}
                                  {canRestart && <Button variant="ghost" className="justify-start" onClick={() => choose("restart")}>Restart</Button>}
                                  {item.canDelete && <Button variant="ghost" className="justify-start text-destructive" onClick={() => choose("delete")}>Delete record</Button>}
                                </>
                              );
                            }}
                          </ActivityActions>
                        )}
                      </TableCell>
                    </TableRow>
                  );
                })}
                {activity.data.drafts.map((draft) => (
                  <TableRow key={draft.id}>
                    <TableCell className="min-w-40 whitespace-normal">
                      <p className="break-all font-medium">{draft.key}</p>
                      <p className="text-muted-foreground">{new Intl.NumberFormat().format(draft.size)} bytes</p>
                    </TableCell>
                    <TableCell>Recovered draft · Local only</TableCell>
                    <TableCell><time dateTime={draft.saved}>{new Date(draft.saved).toLocaleString()}</time></TableCell>
                    <TableCell className="text-right">
                      <ActivityActions label={draft.key}>
                        {(close) => (
                          <a
                            className={buttonVariants({ variant: "ghost", className: "justify-start" })}
                            href={`${activityURL}/drafts/${encodeURIComponent(draft.id)}`}
                            onClick={close}
                          >
                            Download
                          </a>
                        )}
                      </ActivityActions>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </>
      )}
    </div>
  );
}

function ActivityActions({ label, disabled, children }: {
  label: string;
  disabled?: boolean;
  children: (close: () => void) => ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        aria-label={`Actions for ${label}`}
        render={<Button type="button" size="icon" variant="ghost" disabled={disabled} />}
      >
        <Ellipsis aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent align="end" className="w-40 gap-1">
        <PopoverTitle className="sr-only">Actions for {label}</PopoverTitle>
        {children(() => setOpen(false))}
      </PopoverContent>
    </Popover>
  );
}
