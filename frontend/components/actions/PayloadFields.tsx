"use client";

// The payload, rendered field by field in full, never summarized. Unknown
// actions fall back to formatted JSON.

import type {
  AddCommentPayload,
  AppendToPagePayload,
  CreateIssuePayload,
  CreatePagePayload,
  SendEmailPayload,
  TransitionIssuePayload,
  UpdateIssuePayload,
} from "@/lib/types";

export function PayloadFields({
  action,
  payload,
}: {
  action: string;
  payload: unknown;
}) {
  switch (action) {
    case "gmail.send":
    case "gmail.draft":
      return <SendEmailFields payload={payload as SendEmailPayload} />;
    case "jira.create_issue":
      return <CreateIssueFields payload={payload as CreateIssuePayload} />;
    case "jira.update_issue":
      return <UpdateIssueFields payload={payload as UpdateIssuePayload} />;
    case "jira.add_comment":
      return <AddCommentFields payload={payload as AddCommentPayload} />;
    case "jira.transition_issue":
      return (
        <TransitionIssueFields payload={payload as TransitionIssuePayload} />
      );
    case "notion.append_to_page":
      return <AppendToPageFields payload={payload as AppendToPagePayload} />;
    case "notion.create_page":
      return <CreatePageFields payload={payload as CreatePagePayload} />;
    default:
      return <RawPayload payload={payload} />;
  }
}

// Field is one labelled value; long text keeps its line breaks.
function Field({
  label,
  value,
  mono = false,
  block = false,
}: {
  label: string;
  value: string;
  mono?: boolean;
  block?: boolean;
}) {
  if (!value.trim()) return null;
  return (
    <div className={block ? "space-y-1.5" : "grid grid-cols-[5.5rem_minmax(0,1fr)] items-baseline gap-3 text-sm"}>
      <dt className="shrink-0 text-xs text-muted-foreground">
        {label}
      </dt>
      <dd
        className={[
          "min-w-0 text-sm break-words",
          mono ? "font-mono text-xs" : "",
          block ? "whitespace-pre-wrap rounded-lg border border-border bg-background px-3 py-2.5 leading-relaxed" : "",
        ]
          .filter(Boolean)
          .join(" ")}
      >
        {value}
      </dd>
    </div>
  );
}

function SendEmailFields({ payload }: { payload: SendEmailPayload }) {
  return (
    <dl className="space-y-2">
      <Field label="From" value={payload.from ?? ""} />
      {/* One recipient per line so a wrong address stands out. */}
      <Field label="To" value={(payload.to ?? []).join("\n")} block />
      <Field label="Cc" value={(payload.cc ?? []).join("\n")} block />
      <Field label="Subject" value={payload.subject ?? ""} />
      {payload.in_reply_to?.trim() ? (
        <Field label="Replying to" value="an existing thread" />
      ) : null}
      <Field label="Body" value={payload.body ?? ""} block />
    </dl>
  );
}

function CreateIssueFields({ payload }: { payload: CreateIssuePayload }) {
  const project = payload.project_name?.trim()
    ? `${payload.project_key} — ${payload.project_name}`
    : payload.project_key;
  return (
    <dl className="space-y-2">
      <Field label="Project" value={project ?? ""} />
      <Field label="Type" value={payload.issue_type ?? ""} />
      <Field label="Summary" value={payload.summary ?? ""} />
      <Field label="Labels" value={(payload.labels ?? []).join(", ")} />
      <Field label="Due" value={payload.due_date ?? ""} />
      <Field label="Description" value={payload.description ?? ""} block />
    </dl>
  );
}

function UpdateIssueFields({ payload }: { payload: UpdateIssuePayload }) {
  const fields = payload.fields ?? {};
  const before = payload.before ?? {};
  // Show before and after: the request is a change, not a value.
  const rows: { label: string; key: string; next: string }[] = [];
  if (fields.summary !== undefined)
    rows.push({ label: "Summary", key: "summary", next: fields.summary });
  if (fields.description !== undefined)
    rows.push({
      label: "Description",
      key: "description",
      next: fields.description,
    });
  if (fields.due_date !== undefined)
    rows.push({
      label: "Due date",
      key: "due_date",
      next: fields.due_date === "" ? "(cleared)" : fields.due_date,
    });
  if (fields.labels !== undefined)
    rows.push({
      label: "Labels",
      key: "labels",
      next: fields.labels.join(", ") || "(cleared)",
    });

  return (
    <dl className="space-y-3">
      <Field label="Issue" value={payload.key ?? ""} mono />
      {rows.map((row) => (
        <div key={row.key} className="space-y-1">
          <dt className="text-xs font-medium tracking-wide text-muted-foreground uppercase">
            {row.label}
          </dt>
          {before[row.key] !== undefined && (
            <dd className="text-sm whitespace-pre-wrap text-muted-foreground line-through">
              {before[row.key] || "(empty)"}
            </dd>
          )}
          <dd className="text-sm whitespace-pre-wrap">{row.next}</dd>
        </div>
      ))}
    </dl>
  );
}

function AddCommentFields({ payload }: { payload: AddCommentPayload }) {
  const issue = payload.issue_summary?.trim()
    ? `${payload.key} — ${payload.issue_summary}`
    : payload.key;
  return (
    <dl className="space-y-2">
      <Field label="Issue" value={issue ?? ""} />
      <Field label="Comment" value={payload.body ?? ""} block />
    </dl>
  );
}

function TransitionIssueFields({
  payload,
}: {
  payload: TransitionIssuePayload;
}) {
  return (
    <dl className="space-y-2">
      <Field label="Issue" value={payload.key ?? ""} mono />
      <Field label="From" value={payload.from_status ?? "(current status)"} />
      <Field label="To" value={payload.to_status ?? ""} />
    </dl>
  );
}

function AppendToPageFields({ payload }: { payload: AppendToPagePayload }) {
  return (
    <dl className="space-y-2">
      <Field label="Page" value={payload.page_title ?? payload.page_id ?? ""} />
      <Field label="Content" value={payload.markdown ?? ""} block />
    </dl>
  );
}

function CreatePageFields({ payload }: { payload: CreatePagePayload }) {
  return (
    <dl className="space-y-2">
      <Field
        label="Under"
        value={payload.parent_title ?? payload.parent_page_id ?? ""}
      />
      <Field label="Title" value={payload.title ?? ""} />
      <Field label="Content" value={payload.markdown ?? ""} block />
    </dl>
  );
}

// RawPayload is the fallback for an action with no renderer yet.
export function RawPayload({ payload }: { payload: unknown }) {
  return (
    <pre className="overflow-x-auto rounded-md bg-muted p-3 font-mono text-xs">
      {JSON.stringify(payload, null, 2)}
    </pre>
  );
}
