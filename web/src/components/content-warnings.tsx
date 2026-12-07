import { useEffect, useId, useState } from "react";
import {
  AlertTriangle,
  Baby,
  Bird,
  Bug,
  Cat,
  ChevronRight,
  CircleHelp,
  Dog,
  Fish,
} from "lucide-react";
import { Button } from "@/components/ui/button";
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

const INITIAL_TOPIC_COUNT = 8;

function topicIcon(name: string) {
  if (/\bdogs?\b/i.test(name)) return Dog;
  if (/\bcats?\b/i.test(name)) return Cat;
  if (/\b(bab(y|ies)|infants?)\b/i.test(name)) return Baby;
  if (/\bbirds?\b/i.test(name)) return Bird;
  if (/\bfish\b/i.test(name)) return Fish;
  if (/\b(spiders?|insects?|bugs?)\b/i.test(name)) return Bug;
  return CircleHelp;
}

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
      <p className="font-medium text-foreground">
        {topic.topic_name}{" "}
        <span className="font-semibold">{topicAnswer(topic)}</span>
      </p>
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
  const [showAll, setShowAll] = useState(false);
  const [selectedId, setSelectedId] = useState<Topic["topic_id"] | null>(null);
  const detailsId = useId();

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

  const visibleTopics = showAll
    ? votedTopics
    : votedTopics.slice(0, INITIAL_TOPIC_COUNT);
  return (
    <>
      <p>
        Community votes may be incomplete and are not a guarantee of safety.
      </p>
      <ul className="flex flex-wrap gap-2">
        {visibleTopics.map((topic) => {
          const Icon = topicIcon(topic.topic_name);
          const selected = topic.topic_id === selectedId;
          return (
            <li
              key={topic.topic_id}
              className={cn("max-w-full", selected && "w-full")}
            >
              <button
                type="button"
                aria-label={`${topic.topic_name} ${topicAnswer(topic)}`}
                aria-expanded={selected}
                aria-controls={selected ? detailsId : undefined}
                onClick={() => setSelectedId(selected ? null : topic.topic_id)}
                className={cn(
                  "flex min-h-11 max-w-full items-center gap-2 rounded-md border border-border/60 px-3 py-2 text-left text-foreground hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                  selected && "border-primary bg-muted",
                )}
              >
                <Icon className="h-4 w-4 shrink-0" aria-hidden="true" />
                <span className="min-w-0 break-words">{topic.topic_name}</span>
                <span className="shrink-0 font-semibold">
                  {topicAnswer(topic)}
                </span>
              </button>
              {selected && (
                <div id={detailsId} className="mt-2">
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
      {votedTopics.length > INITIAL_TOPIC_COUNT && (
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => {
            if (showAll) setSelectedId(null);
            setShowAll(!showAll);
          }}
        >
          {showAll ? "Show fewer" : `Show all ${votedTopics.length} topics`}
        </Button>
      )}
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
