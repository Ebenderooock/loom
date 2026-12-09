import { useEffect, useId, useState } from "react";
import { AlertTriangle, ChevronRight } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import {
  fetchContentWarningComments,
  fetchContentWarnings,
  type ContentWarningComment,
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

type CommentResult =
  | { status: "loading" }
  | { status: "error"; message: string }
  | { status: "success"; data: ContentWarningComment[] };

type Topic = ContentWarnings["topics"][number];

function topicAnswer(topic: Topic) {
  return topic.yes_sum > topic.no_sum
    ? "Yes"
    : topic.no_sum > topic.yes_sum
      ? "No"
      : "Mixed";
}

function WarningComments({
  mediaType,
  mediaId,
  topicId,
}: Props & { topicId: string | number }) {
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<CommentResult>({ status: "loading" });

  useEffect(() => {
    const controller = new AbortController();
    fetchContentWarningComments(
      mediaType,
      mediaId,
      topicId,
      controller.signal,
    ).then(
      (data) => {
        if (!controller.signal.aborted) setResult({ status: "success", data });
      },
      (error: unknown) => {
        if (!controller.signal.aborted) {
          setResult({
            status: "error",
            message:
              error instanceof Error
                ? error.message
                : "Comments are unavailable. Try again later.",
          });
        }
      },
    );
    return () => controller.abort();
  }, [mediaType, mediaId, topicId, attempt]);

  if (result.status === "loading") {
    return <p role="status">Loading comments…</p>;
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
  if (result.data.length === 0) {
    return (
      <p role="status">No community details are available for this topic.</p>
    );
  }

  return (
    <div className="space-y-2">
      <p className="text-xs text-muted-foreground">
        Community details may contain spoilers.
      </p>
      <ul className="space-y-2">
        {result.data.map((comment) => (
          <li
            key={comment.id}
            className="space-y-1 rounded-md bg-muted/40 p-3 text-sm"
          >
            <p className="font-medium text-foreground">{comment.vote}</p>
            {comment.trigger_description && (
              <p>{comment.trigger_description}</p>
            )}
            {comment.cue_description && (
              <p className="text-muted-foreground">
                Cue: {comment.cue_description}
              </p>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

function WarningTopicDetails({
  topic,
  mediaType,
  mediaId,
}: {
  topic: Topic;
  mediaType: Props["mediaType"];
  mediaId: string;
}) {
  const [commentsOpen, setCommentsOpen] = useState(false);
  const totalVotes = topic.yes_sum + topic.no_sum;
  const yesPercent = Math.max(
    0,
    Math.min(100, Math.round((topic.yes_sum / totalVotes) * 100)),
  );
  return (
    <div className="space-y-3 rounded-md border border-border/60 p-3">
      <div
        role="img"
        aria-label={`Vote split: ${topic.yes_sum} yes and ${topic.no_sum} no`}
        className="flex h-2 w-full overflow-hidden rounded-full bg-muted"
      >
        <span className="bg-primary" style={{ width: `${yesPercent}%` }} />
        <span
          className="bg-muted-foreground/30"
          style={{ width: `${100 - yesPercent}%` }}
        />
      </div>
      <div className="flex justify-between text-xs text-muted-foreground">
        <span>Yes: {topic.yes_sum}</span>
        <span>No: {topic.no_sum}</span>
      </div>
      <Button
        type="button"
        variant="outline"
        size="sm"
        onClick={() => setCommentsOpen((value) => !value)}
      >
        {commentsOpen ? "Hide Comments" : "View Comments"}
      </Button>
      {commentsOpen && (
        <WarningComments
          mediaType={mediaType}
          mediaId={mediaId}
          topicId={topic.topic_id}
        />
      )}
    </div>
  );
}

function WarningResults({ mediaType, mediaId }: Props) {
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<Result>({ status: "loading" });
  const [search, setSearch] = useState("");
  const [selectedId, setSelectedId] = useState<Topic["topic_id"] | null>(null);
  const detailsId = useId();
  const searchId = useId();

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
  const votedTopics = result.data.topics.filter(
    (topic) => topic.yes_sum + topic.no_sum > 0,
  );
  if (votedTopics.length === 0) {
    return (
      <p role="status">
        No voted content warning reports are available. This does not mean the
        title is free of sensitive content.
      </p>
    );
  }

  const visibleTopics = votedTopics.filter((topic) =>
    topic.topic_name
      .toLocaleLowerCase()
      .includes(search.trim().toLocaleLowerCase()),
  );
  return (
    <>
      <p>
        Community votes may be incomplete and are not a guarantee of safety.
      </p>
      <div className="space-y-1">
        <label htmlFor={searchId} className="font-medium text-foreground">
          Search topics
        </label>
        <Input
          id={searchId}
          type="search"
          placeholder="Search content warnings"
          value={search}
          onChange={(event) => {
            setSearch(event.target.value);
            setSelectedId(null);
          }}
        />
      </div>
      {visibleTopics.length === 0 && (
        <p role="status">No voted topics match your search.</p>
      )}
      <ul className="divide-y divide-border/40">
        {visibleTopics.map((topic) => {
          const selected = topic.topic_id === selectedId;
          return (
            <li key={topic.topic_id}>
              <button
                type="button"
                aria-label={`${topic.topic_name} ${topicAnswer(topic)}`}
                aria-expanded={selected}
                aria-controls={selected ? detailsId : undefined}
                onClick={() => setSelectedId(selected ? null : topic.topic_id)}
                className="flex min-h-11 w-full items-center gap-3 py-2 text-left text-foreground hover:bg-muted/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                <span className="min-w-0 flex-1 break-words">
                  {topic.topic_name}
                </span>
                <span className="shrink-0 font-semibold">
                  {topicAnswer(topic)}
                </span>
                <ChevronRight
                  aria-hidden="true"
                  className={cn(
                    "h-4 w-4 shrink-0 transition-transform motion-reduce:transition-none",
                    selected && "rotate-90",
                  )}
                />
              </button>
              {selected && (
                <div id={detailsId} className="pb-3">
                  <WarningTopicDetails
                    key={topic.topic_id}
                    topic={topic}
                    mediaType={mediaType}
                    mediaId={mediaId}
                  />
                </div>
              )}
            </li>
          );
        })}
      </ul>
    </>
  );
}

export function ContentWarnings({ mediaType, mediaId }: Props) {
  const [open, setOpen] = useState(false);

  return (
    <section className="border-t border-border/40">
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogTrigger asChild>
          <button
            type="button"
            className="flex min-h-11 w-full items-center gap-2 text-sm font-semibold text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <AlertTriangle className="h-4 w-4" aria-hidden="true" />
            Content warnings
            <ChevronRight aria-hidden="true" className="ml-auto h-4 w-4" />
          </button>
        </DialogTrigger>
        <DialogContent className="w-[calc(100%-2rem)] max-w-2xl">
          <DialogHeader>
            <DialogTitle>Content warnings</DialogTitle>
            <DialogDescription>May contain spoilers.</DialogDescription>
          </DialogHeader>
          <div className="space-y-3 text-sm text-muted-foreground">
            <WarningResults
              key={`${mediaType}:${mediaId}`}
              {...{ mediaType, mediaId }}
            />
            <p>
              <a
                href="https://www.doesthedogdie.com/"
                target="_blank"
                rel="noopener noreferrer"
                className="underline underline-offset-2 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                Powered by DoesTheDogDie.com
              </a>
            </p>
          </div>
        </DialogContent>
      </Dialog>
    </section>
  );
}
