import { useEffect, useId, useState } from "react";
import { AlertTriangle, ChevronRight } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  fetchContentWarnings,
  type ContentWarnings,
} from "@/lib/content-warnings-api";
import { cn } from "@/lib/utils";

type Props = {
  mediaType: "movie" | "series";
  mediaId: string;
};

type Result =
  | { status: "loading" }
  | { status: "error"; message: string }
  | { status: "success"; data: ContentWarnings };

function WarningResults({ mediaType, mediaId }: Props) {
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<Result>({ status: "loading" });

  useEffect(() => {
    const controller = new AbortController();
    fetchContentWarnings(mediaType, mediaId, controller.signal).then(
      (data) => {
        if (!controller.signal.aborted) setResult({ status: "success", data });
      },
      (error: unknown) => {
        if (!controller.signal.aborted)
          setResult({
            status: "error",
            message:
              error instanceof Error
                ? error.message
                : "Content warnings are unavailable. Try again later.",
          });
      },
    );
    return () => controller.abort();
  }, [mediaType, mediaId, attempt]);

  if (result.status === "loading") {
    return <p role="status">Loading content warnings…</p>;
  }
  if (result.status === "error") {
    return (
      <div role="alert" className="space-y-2">
        <p>{result.message}</p>
        <Button
          variant="outline"
          size="sm"
          onClick={() => {
            setResult({ status: "loading" });
            setAttempt((value) => value + 1);
          }}
        >
          Retry
        </Button>
      </div>
    );
  }
  if (result.data.topics.length === 0) {
    return (
      <p role="status">
        No content warning reports are available. This does not mean the title
        is free of sensitive content.
      </p>
    );
  }

  return (
    <>
      <p>
        Community votes may be incomplete and are not a guarantee of safety.
      </p>
      <ul className="divide-y divide-border/40">
        {result.data.topics.map((topic) => (
          <li key={topic.topic_id} className="space-y-1 py-2">
            <p className="font-medium text-foreground">{topic.topic_name}</p>
            <p>
              Yes: {topic.yes_sum} · No: {topic.no_sum} · Comments:{" "}
              {topic.num_comments}
              {topic.yes_sum === 0 && topic.no_sum === 0 && " · No votes yet"}
            </p>
          </li>
        ))}
      </ul>
    </>
  );
}

export function ContentWarnings({ mediaType, mediaId }: Props) {
  const [open, setOpen] = useState(false);
  const contentId = useId();

  return (
    <section className="border-t border-border/40">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={contentId}
        onClick={() => setOpen((value) => !value)}
        className="flex min-h-11 w-full items-center gap-2 text-sm font-semibold text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <AlertTriangle className="h-4 w-4" aria-hidden="true" />
        Content warnings
        <ChevronRight
          aria-hidden="true"
          className={cn(
            "ml-auto h-4 w-4 transition-transform motion-reduce:transition-none",
            open && "rotate-90",
          )}
        />
      </button>
      <p className="pb-3 text-sm text-muted-foreground">
        May contain spoilers.{" "}
        <a
          href="https://www.doesthedogdie.com/"
          target="_blank"
          rel="noopener noreferrer"
          className="underline underline-offset-2 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          Powered by DoesTheDogDie.com
        </a>
      </p>
      <div id={contentId} hidden={!open}>
        {open && (
          <div className="space-y-3 pb-4 text-sm text-muted-foreground">
            <WarningResults
              key={`${mediaType}:${mediaId}`}
              {...{ mediaType, mediaId }}
            />
          </div>
        )}
      </div>
    </section>
  );
}
