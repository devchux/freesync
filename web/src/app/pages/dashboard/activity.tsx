import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Ellipsis } from "lucide-react";
import { useState, type ReactNode } from "react";
import { isAxiosError } from "axios";
import { Link } from "react-router-dom";
import { Button, buttonVariants } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTitle, PopoverTrigger } from "@/components/ui/popover";
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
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

const badgeTones = {
  active: "bg-blue-100 text-blue-900",
  success: "bg-emerald-100 text-emerald-900",
  warning: "bg-amber-100 text-amber-950",
  error: "bg-destructive/10 text-destructive",
  neutral: "bg-muted text-muted-foreground",
};

const stateTones = {
  running: "active",
  ready: "warning",
  publishing: "active",
  completed: "success",
  failed: "error",
  stopped: "neutral",
  "needs attention": "warning",
} as const satisfies Record<keyof typeof stateLabels, keyof typeof badgeTones>;

function StatusBadge({ tone, children }: { tone: keyof typeof badgeTones; children: ReactNode }) {
  return (
    <span className={`inline-block rounded-full px-2 py-0.5 text-xs font-medium ${badgeTones[tone]}`}>
      {children}
    </span>
  );
}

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
            <div className="min-w-0 rounded-lg border">
              <Table>
                <TableCaption className="sr-only">Drive activity</TableCaption>
                <TableHeader>
                  <TableRow>
                    <TableHead scope="col" className="px-3 sm:px-4">Activity</TableHead>
                    <TableHead scope="col" className="px-3 sm:px-4">Status</TableHead>
                    <TableHead scope="col" className="px-3 sm:px-4">Updated</TableHead>
                    <TableHead scope="col" className="w-px px-3 sm:px-4">Actions</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {issues.map((issue) => (
                    <TableRow key={issue.id}>
                      <TableHead scope="row" className="min-w-40 whitespace-normal wrap-anywhere px-3 py-2 sm:px-4">{issue.key}</TableHead>
                      <TableCell className="min-w-36 whitespace-normal px-3 sm:px-4">
                        <StatusBadge tone={issue.conflict ? "error" : "warning"}>
                          {issue.conflict ? "Cloud revision conflict" : "Sync needs attention"}
                        </StatusBadge>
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
                        <TableHead scope="row" className="min-w-40 whitespace-normal wrap-anywhere px-3 py-2 sm:px-4">
                          <p className="font-medium">{item.program}</p>
                          <p className="font-normal text-muted-foreground">{item.folder === "." ? "Drive root" : item.folder}</p>
                        </TableHead>
                        <TableCell className="min-w-36 whitespace-normal px-3 sm:px-4">
                          <StatusBadge tone={stateTones[item.state]}>
                            {item.terminal && item.state === "running" ? "Running in terminal · Uploads paused" : stateLabels[item.state]}
                          </StatusBadge>
                          {item.message && <p className="break-words text-muted-foreground">{item.message}</p>}
                          {canRestart && !item.canDelete && (
                            <p className="text-muted-foreground">Wait for queued changes before deleting this record.</p>
                          )}
                        </TableCell>
                        <TableCell className="px-3 text-muted-foreground sm:px-4"><time dateTime={item.updated}>{new Date(item.updated).toLocaleString()}</time></TableCell>
                        <TableCell className="px-3 sm:px-4">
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
                      <TableHead scope="row" className="min-w-40 whitespace-normal wrap-anywhere px-3 py-2 sm:px-4">
                        <p className="font-medium">{draft.key}</p>
                        <p className="font-normal text-muted-foreground">{new Intl.NumberFormat().format(draft.size)} bytes</p>
                      </TableHead>
                      <TableCell className="px-3 sm:px-4">
                        <StatusBadge tone="warning">Recovered draft · Local only</StatusBadge>
                      </TableCell>
                      <TableCell className="px-3 text-muted-foreground sm:px-4"><time dateTime={draft.saved}>{new Date(draft.saved).toLocaleString()}</time></TableCell>
                      <TableCell className="px-3 sm:px-4">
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
            </div>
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
