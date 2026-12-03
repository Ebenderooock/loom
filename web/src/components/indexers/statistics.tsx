import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useApiClient } from "@/lib/api-client";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

interface Rate {
  value: number | null;
  numerator: number;
  denominator: number;
}

export interface StatisticsRow {
  indexer_id: string;
  indexer_name: string;
  configured: boolean;
  enabled: boolean;
  search: {
    successful: number;
    failed: number;
    cancelled: number;
    skipped: number;
    raw_results: number;
    usable_results: number;
    empty: number;
    response_ms: number;
    response_samples: number;
    yield: Rate;
  };
  matching: { identity: Rate; quality: Rate; reasons: Record<string, number> };
  acquisition: {
    attempts: number;
    queued: number;
    pending_submissions: number;
    submission_errors: Record<string, number>;
    downloads: Record<string, number>;
    completion: Rate;
    imports: {
      successful: number;
      confirmed_indexer_failures: number;
      neutral_failures: number;
      partial: number;
      pending: number;
      review: number;
    };
    import_responsibility: Record<string, number>;
    import_reliability: Rate;
  };
}

interface StatisticsReport {
  from: string;
  to: string;
  tracking_since: string;
  complete: boolean;
  last_collection_gap?: string;
  data: StatisticsRow[];
}

function RateValue({ rate }: { rate: Rate }) {
  return (
    <div className="tabular-nums">
      <div>
        {rate.value === null
          ? "Not evaluated"
          : `${(rate.value * 100).toFixed(0)}%`}
      </div>
      <div className="text-xs text-muted-foreground">
        {rate.numerator.toLocaleString()} / {rate.denominator.toLocaleString()}
      </div>
    </div>
  );
}

function Breakdown({
  title,
  values,
}: {
  title: string;
  values: Record<string, number>;
}) {
  const entries = Object.entries(values).filter(([, n]) => n > 0);
  return (
    <div>
      <h4 className="mb-2 text-sm font-medium">{title}</h4>
      {entries.length === 0 ? (
        <p className="text-xs text-muted-foreground">No observations</p>
      ) : (
        <dl className="space-y-1 text-xs">
          {entries.map(([key, n]) => (
            <div className="flex justify-between gap-4" key={key}>
              <dt>{key.replaceAll("_", " ")}</dt>
              <dd className="tabular-nums">{n.toLocaleString()}</dd>
            </div>
          ))}
        </dl>
      )}
    </div>
  );
}

export function StatisticsTable({ items }: { items: StatisticsRow[] }) {
  const [sort, setSort] = useState("name");
  const [descending, setDescending] = useState(false);
  const [selectedID, setSelectedID] = useState<string>();
  const selected = items.find((item) => item.indexer_id === selectedID);
  const sorted = [...items].sort((a, b) => {
    const value = (row: StatisticsRow): number => {
      switch (sort) {
        case "searches":
          return (
            row.search.successful + row.search.failed + row.search.cancelled
          );
        case "yield":
          return row.search.yield.value ?? -1;
        case "identity":
          return row.matching.identity.value ?? -1;
        case "quality":
          return row.matching.quality.value ?? -1;
        case "downloads":
          return row.acquisition.completion.value ?? -1;
        case "imports":
          return row.acquisition.import_reliability.value ?? -1;
        default:
          return 0;
      }
    };
    const order =
      sort === "name"
        ? a.indexer_name.localeCompare(b.indexer_name)
        : value(a) - value(b);
    return descending ? -order : order;
  });
  function heading(key: string, label: string) {
    return (
      <TableHead
        aria-sort={
          sort === key ? (descending ? "descending" : "ascending") : "none"
        }
      >
        <Button
          variant="ghost"
          size="sm"
          onClick={() => {
            setSort(key);
            setDescending(sort === key ? !descending : key !== "name");
          }}
        >
          {label}
          {sort === key ? (descending ? " ↓" : " ↑") : ""}
        </Button>
      </TableHead>
    );
  }
  return (
    <div className="space-y-4">
      <div className="overflow-x-auto rounded-md border">
        <Table>
          <TableHeader>
            <TableRow>
              {heading("name", "Indexer")}
              {heading("searches", "Searches")}
              {heading("yield", "Results / search")}
              {heading("identity", "Title / identity")}
              {heading("quality", "Allowed quality")}
              {heading("downloads", "Download completion")}
              {heading("imports", "Import reliability")}
            </TableRow>
          </TableHeader>
          <TableBody>
            {sorted.map((row) => {
              const s = row.search;
              const a = row.acquisition;
              return (
                <TableRow key={row.indexer_id}>
                  <TableCell>
                    <Button
                      variant="link"
                      className="h-auto p-0 text-left"
                      aria-expanded={selectedID === row.indexer_id}
                      onClick={() =>
                        setSelectedID(
                          selectedID === row.indexer_id
                            ? undefined
                            : row.indexer_id,
                        )
                      }
                    >
                      {row.indexer_name}
                    </Button>
                    <div className="mt-1">
                      {!row.configured ? (
                        <Badge variant="outline">Deleted</Badge>
                      ) : !row.enabled ? (
                        <Badge variant="outline">Disabled</Badge>
                      ) : null}
                    </div>
                  </TableCell>
                  <TableCell className="tabular-nums">
                    {s.successful + s.failed + s.cancelled}
                    <p className="text-xs text-muted-foreground">
                      {s.failed} failed · {s.empty} empty
                    </p>
                  </TableCell>
                  <TableCell className="tabular-nums">
                    {s.yield.value === null
                      ? "No activity"
                      : s.yield.value.toFixed(1)}
                    <p className="text-xs text-muted-foreground">
                      {s.usable_results} usable / {s.raw_results} received
                    </p>
                  </TableCell>
                  <TableCell>
                    <RateValue rate={row.matching.identity} />
                  </TableCell>
                  <TableCell>
                    <RateValue rate={row.matching.quality} />
                  </TableCell>
                  <TableCell>
                    <RateValue rate={a.completion} />
                    <p className="text-xs text-muted-foreground">
                      {a.queued} queued
                    </p>
                  </TableCell>
                  <TableCell>
                    <RateValue rate={a.import_reliability} />
                    <p className="text-xs text-muted-foreground">
                      {a.imports.successful} imported ·{" "}
                      {a.imports.neutral_failures} neutral
                    </p>
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </div>
      {selected && (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">
              {selected.indexer_name}: breakdown
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <p className="text-xs text-muted-foreground">
              {selected.indexer_id} · {selected.search.skipped} skipped searches
              · {selected.search.cancelled} cancelled searches
              {selected.search.response_samples > 0 &&
                ` · ${Math.round(selected.search.response_ms / selected.search.response_samples)} ms mean response`}
            </p>
            <div className="grid gap-6 sm:grid-cols-2 lg:grid-cols-4">
              <Breakdown
                title="Search suitability rejections"
                values={selected.matching.reasons}
              />
              <Breakdown
                title="Submission outcomes"
                values={{
                  queued: selected.acquisition.queued,
                  pending: selected.acquisition.pending_submissions,
                  ...selected.acquisition.submission_errors,
                }}
              />
              <Breakdown
                title="Download outcomes"
                values={selected.acquisition.downloads}
              />
              <Breakdown
                title="Import responsibility"
                values={selected.acquisition.import_responsibility}
              />
            </div>
            <Breakdown
              title="Import outcomes (partial overlaps neutral or confirmed)"
              values={selected.acquisition.imports}
            />
            <p className="text-xs text-muted-foreground">
              Neutral failures do not count against this indexer. A check
              rejection alone does not establish provider fault. No independent
              delivered-content verifier is currently available; unproven title
              or quality discrepancies remain neutral.
            </p>
          </CardContent>
        </Card>
      )}
    </div>
  );
}

export function IndexerStatistics() {
  const api = useApiClient();
  const [days, setDays] = useState("30");
  const [media, setMedia] = useState("");
  const query = useQuery({
    queryKey: ["indexer-statistics", days, media],
    queryFn: () =>
      api.get<StatisticsReport>(
        `/indexers/stats?days=${days}&media_type=${media}`,
      ),
    refetchInterval: 30_000,
  });
  return (
    <section
      className="space-y-4"
      aria-label="Indexer effectiveness statistics"
    >
      <div className="flex flex-wrap items-end gap-4">
        <div className="space-y-1">
          <Label htmlFor="stats-period">Reporting period</Label>
          <select
            id="stats-period"
            className="block h-9 rounded-md border bg-background px-3 text-sm"
            value={days}
            onChange={(e) => setDays(e.target.value)}
          >
            <option value="7">Last 7 days</option>
            <option value="30">Last 30 days</option>
            <option value="90">Last 90 days</option>
          </select>
        </div>
        <div className="space-y-1">
          <Label htmlFor="stats-media">Media</Label>
          <select
            id="stats-media"
            className="block h-9 rounded-md border bg-background px-3 text-sm"
            value={media}
            onChange={(e) => setMedia(e.target.value)}
          >
            <option value="">All media</option>
            <option value="movie">Movies</option>
            <option value="tv">TV</option>
            <option value="music">Music</option>
            <option value="other">Unscoped</option>
          </select>
        </div>
      </div>
      <p className="max-w-4xl text-sm text-muted-foreground">
        Compare relevance, quality suitability, and delivery separately. Import
        reliability counts successful imports and confirmed indexer-caused
        failures only. Application errors, policy/check rejections, and
        uncertain causes stay neutral.
      </p>
      {query.isPending ? (
        <Skeleton aria-label="Loading statistics" className="h-48 w-full" />
      ) : query.isError ? (
        <div role="alert" className="space-y-2 rounded-md border p-4">
          <p>Could not load indexer statistics.</p>
          <Button variant="outline" onClick={() => void query.refetch()}>
            Retry
          </Button>
        </div>
      ) : (
        query.data && (
          <>
            <p className="text-xs text-muted-foreground">
              Tracking since{" "}
              {new Date(query.data.tracking_since).toLocaleString()}. Retained
              for 90 days; no historical backfill.
            </p>
            {!query.data.complete && (
              <p role="alert" className="rounded-md border p-3 text-sm">
                Collection is incomplete. Some activity may be missing
                {query.data.last_collection_gap
                  ? ` (last gap: ${new Date(query.data.last_collection_gap).toLocaleString()})`
                  : ""}
                .
              </p>
            )}
            {query.data.data.length === 0 ? (
              <p className="rounded-md border p-6 text-sm text-muted-foreground">
                No indexers or retained activity. Configure an indexer and run a
                search to start comparing results.
              </p>
            ) : (
              <StatisticsTable items={query.data.data} />
            )}
            <p className="max-w-4xl text-xs text-muted-foreground">
              Rates show matched / evaluated counts; small samples are not
              conclusive. Quality suitability reflects your profile, not
              provider fault. Search counts use observation time; download and
              import outcomes follow attempts started in this period, including
              later outcomes. Pending, cancelled, and unknown downloads do not
              lower completion rates.
            </p>
          </>
        )
      )}
    </section>
  );
}
