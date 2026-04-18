"use client";

import { useEffect, useState } from "react";

type Runner = {
  id: number;
  installation_id: number;
  name: string;
  labels: string[] | null;
  runner_class: string;
  status: string;
  host_id?: string | null;
  vm_id?: string | null;
  job_id?: number | null;
  run_id?: number | null;
  created_at: string;
  registered_at?: string | null;
  started_at?: string | null;
  terminated_at?: string | null;
};

type JobEvent = {
  id: number;
  delivery_id: string;
  action: string;
  job_id: number;
  run_id: number;
  name: string;
  status: string;
  conclusion: string;
  labels: string[] | null;
  runner_name: string;
  repo_full_name: string;
  installation_id: number;
  received_at: string;
};

type Tab = "runners" | "jobs";

function relativeTime(iso?: string | null): string {
  if (!iso) return "-";
  const t = new Date(iso).getTime();
  if (Number.isNaN(t)) return "-";
  const diff = Math.max(0, Date.now() - t);
  const s = Math.floor(diff / 1000);
  if (s < 60) return `${s}s ago`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ago`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h ago`;
  const d = Math.floor(h / 24);
  return `${d}d ago`;
}

function formatDuration(seconds: number): string {
  if (seconds < 0) seconds = 0;
  const s = Math.floor(seconds);
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  const rem = s % 60;
  if (m < 60) return rem ? `${m}m ${rem}s` : `${m}m`;
  const h = Math.floor(m / 60);
  const mRem = m % 60;
  return mRem ? `${h}h ${mRem}m` : `${h}h`;
}

function bootSeconds(r: Runner): number | null {
  if (!r.registered_at || !r.created_at) return null;
  const a = new Date(r.created_at).getTime();
  const b = new Date(r.registered_at).getTime();
  if (Number.isNaN(a) || Number.isNaN(b)) return null;
  return Math.max(0, (b - a) / 1000);
}

function bootColorClass(sec: number): string {
  if (sec < 3) return "text-green-400";
  if (sec <= 20) return "text-yellow-300";
  return "text-red-400";
}

function runtimeSeconds(r: Runner, now: number): number | null {
  const terminalStates = new Set(["terminated", "cancelled", "failed"]);
  if (r.status === "running") {
    if (!r.started_at) return null;
    const t = new Date(r.started_at).getTime();
    if (Number.isNaN(t)) return null;
    return Math.max(0, (now - t) / 1000);
  }
  if (terminalStates.has(r.status)) {
    const end = r.terminated_at ? new Date(r.terminated_at).getTime() : NaN;
    const start = r.started_at ? new Date(r.started_at).getTime() : NaN;
    if (!Number.isNaN(end) && !Number.isNaN(start)) {
      return Math.max(0, (end - start) / 1000);
    }
    // fallback: started_at - created_at
    const created = r.created_at ? new Date(r.created_at).getTime() : NaN;
    if (!Number.isNaN(start) && !Number.isNaN(created)) {
      return Math.max(0, (start - created) / 1000);
    }
    return null;
  }
  return null;
}

function runnerStatusClass(status: string): string {
  switch (status) {
    case "pending":
    case "launching":
      return "bg-yellow-500/15 text-yellow-300 ring-yellow-500/30";
    case "registered":
      return "bg-cyan-500/15 text-cyan-300 ring-cyan-500/30";
    case "running":
      return "bg-green-500/15 text-green-300 ring-green-500/30";
    case "terminated":
      return "bg-zinc-500/15 text-zinc-300 ring-zinc-500/30";
    case "cancelled":
      return "bg-orange-500/15 text-orange-300 ring-orange-500/30";
    case "failed":
      return "bg-red-500/15 text-red-300 ring-red-500/30";
    default:
      return "bg-zinc-500/15 text-zinc-300 ring-zinc-500/30";
  }
}

function runnerStatusPulse(status: string): boolean {
  return status === "pending" || status === "launching" || status === "running";
}

function jobStatusClass(status: string): string {
  switch (status) {
    case "queued":
      return "bg-yellow-500/15 text-yellow-300 ring-yellow-500/30";
    case "in_progress":
      return "bg-blue-500/15 text-blue-300 ring-blue-500/30";
    case "completed":
      return "bg-green-500/15 text-green-300 ring-green-500/30";
    default:
      return "bg-zinc-500/15 text-zinc-300 ring-zinc-500/30";
  }
}

function conclusionClass(c: string): string {
  switch (c) {
    case "success":
      return "bg-green-500/15 text-green-300 ring-green-500/30";
    case "failure":
      return "bg-red-500/15 text-red-300 ring-red-500/30";
    case "cancelled":
      return "bg-orange-500/15 text-orange-300 ring-orange-500/30";
    case "skipped":
      return "bg-zinc-500/15 text-zinc-300 ring-zinc-500/30";
    default:
      return "bg-transparent text-zinc-500 ring-transparent";
  }
}

function Badge({
  children,
  className,
  pulse,
}: {
  children: React.ReactNode;
  className?: string;
  pulse?: boolean;
}) {
  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-md px-2 py-0.5 text-xs font-medium ring-1 ring-inset ${
        className ?? ""
      }`}
    >
      {pulse && (
        <span className="relative inline-flex h-1.5 w-1.5">
          <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-current opacity-60" />
          <span className="relative inline-flex h-1.5 w-1.5 rounded-full bg-current" />
        </span>
      )}
      {children}
    </span>
  );
}

export default function Home() {
  const [tab, setTab] = useState<Tab>("runners");
  const [runners, setRunners] = useState<Runner[]>([]);
  const [jobs, setJobs] = useState<JobEvent[]>([]);
  const [connected, setConnected] = useState(true);
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    let cancelled = false;

    async function load() {
      try {
        const [rRes, jRes] = await Promise.all([
          fetch("/api/runners?limit=100", { cache: "no-store" }),
          fetch("/api/jobs?limit=100", { cache: "no-store" }),
        ]);
        if (!rRes.ok || !jRes.ok) throw new Error("bad status");
        const [rJson, jJson] = await Promise.all([rRes.json(), jRes.json()]);
        if (cancelled) return;
        setRunners(Array.isArray(rJson) ? rJson : []);
        setJobs(Array.isArray(jJson) ? jJson : []);
        setConnected(true);
      } catch {
        if (!cancelled) setConnected(false);
      }
    }

    load();
    const poll = setInterval(load, 2000);
    const retick = setInterval(() => setNow(Date.now()), 1000);
    return () => {
      cancelled = true;
      clearInterval(poll);
      clearInterval(retick);
    };
  }, []);

  const totalRunners = runners.length;
  const runningCount = runners.filter((r) => r.status === "running").length;
  const failedCount = runners.filter((r) => r.status === "failed").length;

  return (
    <div className="min-h-screen">
      <header className="border-b border-white/10 sticky top-0 z-10 bg-[var(--background)]/80 backdrop-blur">
        <div className="mx-auto max-w-7xl px-6 h-14 flex items-center justify-between">
          <div className="flex items-center gap-3">
            <span className="text-lg font-semibold tracking-tight">blaze</span>
            <span className="text-xs text-zinc-500">
              GitHub Actions runner platform
            </span>
          </div>
          <div className="flex items-center gap-2 text-xs">
            <span
              className={`h-2 w-2 rounded-full ${
                connected ? "bg-green-400" : "bg-red-500"
              }`}
            />
            <span className="text-zinc-400">
              {connected ? "connected" : "disconnected"}
            </span>
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-7xl px-6 py-6">
        <div className="mb-4 flex flex-wrap items-center gap-6 rounded-lg border border-white/10 bg-white/[0.02] px-4 py-3">
          <Stat label="Total" value={totalRunners} />
          <Stat label="Running" value={runningCount} valueClass="text-green-400" />
          <Stat label="Failed" value={failedCount} valueClass="text-red-400" />
        </div>

        <div className="flex items-center gap-1 border-b border-white/10 mb-4">
          <TabButton
            active={tab === "runners"}
            onClick={() => setTab("runners")}
            label="Runners"
            count={runners.length}
          />
          <TabButton
            active={tab === "jobs"}
            onClick={() => setTab("jobs")}
            label="Jobs"
            count={jobs.length}
          />
        </div>

        {tab === "runners" ? (
          <RunnersTable runners={runners} now={now} />
        ) : (
          <JobsTable jobs={jobs} />
        )}
      </main>
    </div>
  );
}

function Stat({
  label,
  value,
  valueClass,
}: {
  label: string;
  value: number;
  valueClass?: string;
}) {
  return (
    <div className="flex items-baseline gap-2">
      <span className="text-xs uppercase tracking-wider text-zinc-500">
        {label}
      </span>
      <span className={`text-lg font-semibold tabular-nums ${valueClass ?? "text-zinc-200"}`}>
        {value}
      </span>
    </div>
  );
}

function TabButton({
  active,
  onClick,
  label,
  count,
}: {
  active: boolean;
  onClick: () => void;
  label: string;
  count: number;
}) {
  return (
    <button
      onClick={onClick}
      className={`relative px-3 py-2 text-sm font-medium transition-colors ${
        active
          ? "text-white"
          : "text-zinc-500 hover:text-zinc-300"
      }`}
    >
      <span>{label}</span>
      <span className="ml-2 text-xs text-zinc-600">{count}</span>
      {active && (
        <span className="absolute left-0 right-0 -bottom-px h-px bg-white" />
      )}
    </button>
  );
}

function RunnersTable({ runners, now }: { runners: Runner[]; now: number }) {
  if (runners.length === 0) {
    return (
      <EmptyState
        title="No runners yet."
        hint={
          <>
            Trigger a workflow with{" "}
            <code className="rounded bg-white/10 px-1.5 py-0.5 font-mono text-xs">
              runs-on: blaze-ubuntu-x64-4x
            </code>
            .
          </>
        }
      />
    );
  }

  return (
    <div className="overflow-hidden rounded-lg border border-white/10">
      <table className="min-w-full divide-y divide-white/10 text-sm">
        <thead className="bg-white/5 text-left text-xs uppercase tracking-wider text-zinc-500">
          <tr>
            <Th>ID</Th>
            <Th>Class</Th>
            <Th>Status</Th>
            <Th>Host</Th>
            <Th>Job ID</Th>
            <Th>Boot</Th>
            <Th>Runtime</Th>
            <Th>Age</Th>
          </tr>
        </thead>
        <tbody className="divide-y divide-white/5">
          {runners.map((r) => {
            const boot = bootSeconds(r);
            const runtime = runtimeSeconds(r, now);
            return (
              <tr key={r.id} className="hover:bg-white/[0.02]">
                <Td className="font-mono text-zinc-400">
                  <span title={r.vm_id ?? undefined}>{r.id}</span>
                </Td>
                <Td className="font-mono">{r.runner_class}</Td>
                <Td>
                  <Badge
                    className={runnerStatusClass(r.status)}
                    pulse={runnerStatusPulse(r.status)}
                  >
                    {r.status}
                  </Badge>
                </Td>
                <Td className="font-mono text-zinc-300">
                  {r.host_id ?? <span className="text-zinc-600">—</span>}
                </Td>
                <Td className="font-mono text-zinc-400">
                  {r.job_id ?? "-"}
                </Td>
                <Td className="font-mono tabular-nums">
                  {boot === null ? (
                    <span className="text-zinc-600">—</span>
                  ) : (
                    <span className={bootColorClass(boot)}>
                      {formatDuration(boot)}
                    </span>
                  )}
                </Td>
                <Td className="font-mono tabular-nums text-zinc-300">
                  {runtime === null ? (
                    <span className="text-zinc-600">—</span>
                  ) : (
                    formatDuration(runtime)
                  )}
                </Td>
                <Td className="text-zinc-400">{relativeTime(r.created_at)}</Td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

function JobsTable({ jobs }: { jobs: JobEvent[] }) {
  if (jobs.length === 0) {
    return (
      <EmptyState
        title="No jobs yet."
        hint="Waiting for workflow_job webhook events."
      />
    );
  }

  return (
    <div className="overflow-hidden rounded-lg border border-white/10">
      <table className="min-w-full divide-y divide-white/10 text-sm">
        <thead className="bg-white/5 text-left text-xs uppercase tracking-wider text-zinc-500">
          <tr>
            <Th>Received</Th>
            <Th>Action</Th>
            <Th>Job ID</Th>
            <Th>Labels</Th>
            <Th>Repo</Th>
            <Th>Status</Th>
            <Th>Conclusion</Th>
          </tr>
        </thead>
        <tbody className="divide-y divide-white/5">
          {jobs.map((j) => (
            <tr key={j.id} className="hover:bg-white/[0.02]">
              <Td className="text-zinc-400">{relativeTime(j.received_at)}</Td>
              <Td className="font-mono text-zinc-300">{j.action}</Td>
              <Td className="font-mono text-zinc-400">{j.job_id}</Td>
              <Td>
                <div className="flex flex-wrap gap-1">
                  {(j.labels ?? []).map((l) => (
                    <Badge
                      key={l}
                      className="bg-white/5 text-zinc-300 ring-white/10"
                    >
                      {l}
                    </Badge>
                  ))}
                </div>
              </Td>
              <Td className="text-zinc-300">{j.repo_full_name}</Td>
              <Td>
                <Badge className={jobStatusClass(j.status)}>{j.status}</Badge>
              </Td>
              <Td>
                {j.conclusion ? (
                  <Badge className={conclusionClass(j.conclusion)}>
                    {j.conclusion}
                  </Badge>
                ) : (
                  <span className="text-zinc-600">-</span>
                )}
              </Td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Th({ children }: { children: React.ReactNode }) {
  return <th className="px-4 py-2 font-medium">{children}</th>;
}

function Td({
  children,
  className,
}: {
  children: React.ReactNode;
  className?: string;
}) {
  return (
    <td className={`px-4 py-3 align-middle ${className ?? ""}`}>{children}</td>
  );
}

function EmptyState({
  title,
  hint,
}: {
  title: string;
  hint: React.ReactNode;
}) {
  return (
    <div className="rounded-lg border border-dashed border-white/10 bg-white/[0.02] px-6 py-16 text-center">
      <p className="text-sm font-medium text-zinc-300">{title}</p>
      <p className="mt-1 text-sm text-zinc-500">{hint}</p>
    </div>
  );
}

