// The flagship demo run (docs/demo.md, question 3): the seeded Vantage Labs
// corpus and its "Atlas" launch. Real tool names; arguments and results follow
// the seeded corpus. Nothing here is a real customer.

export type Source = "jira" | "notion" | "gmail" | "answer";

export const STAGES: { src: Source; name: string; h: string; p: string }[] = [
  { src: "jira", name: "Jira", h: "It starts where the work is tracked", p: "Four Atlas issues are blocked. The reasons sit in the comments, so it reads them." },
  { src: "notion", name: "Notion", h: "Jira never names the vendor", p: "The Q2 plan in Notion does: Nordwind Payments, with a sandbox due 29 May." },
  { src: "gmail", name: "Gmail", h: "The cause is in an email", p: "It searches the mail with the name it just learned, and finds the delay notice." },
  { src: "answer", name: "Answer", h: "Then it answers, or says it can’t", p: "Each sentence cites its source. Ask for a figure nobody wrote down and it says so." },
];

export const STEPS: { src: Source; tool: string; arg: string; res: string }[] = [
  { src: "jira", tool: "jira_list_projects", arg: "", res: "3 projects" },
  { src: "jira", tool: "jira_search_issues", arg: "project ATLAS, label blocked", res: "4 issues" },
  { src: "jira", tool: "jira_get_comments", arg: "Integrate refunds API with the payment provider sandbox", res: "waiting on the provider" },
  { src: "notion", tool: "notion_search", arg: "Atlas payment provider", res: "Atlas Q2 Plan" },
  { src: "notion", tool: "notion_get_page", arg: "Atlas Q2 Plan", res: "Nordwind, due 29 May" },
  { src: "gmail", tool: "gmail_search", arg: "from Nordwind, refunds sandbox", res: "4 messages" },
  { src: "gmail", tool: "gmail_get_message", arg: "v3 refunds sandbox delayed", res: "8 June, no firm date" },
  { src: "answer", tool: "answer", arg: "three sentences, three citations", res: "finished" },
];

// The answer's three citations, in the order the sentences use them.
export const CITES: { src: Source; title: string }[] = [
  { src: "jira", title: "Launch readiness review for the billing platform" },
  { src: "notion", title: "Atlas Q2 Plan" },
  { src: "gmail", title: "v3 refunds sandbox delayed" },
];
