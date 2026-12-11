import type { Metadata } from "next";
import Link from "next/link";

import { CONTACT_URL, DocPage, H3, List, Note, REPO, Section, Steps } from "@/components/docs/DocPage";

export const metadata: Metadata = {
  title: "Setup guide · Cortex",
  description: "Sign in, add your OpenAI key, connect Jira, Notion and Gmail, and ask your first question.",
};

const toc: [string, string][] = [
  ["sign-in", "1. Sign in"],
  ["key", "2. Add your OpenAI key"],
  ["sources", "3. Choose what Cortex reads"],
  ["jira", "Connect Jira"],
  ["notion", "Connect Notion"],
  ["gmail", "Connect Gmail"],
  ["ask", "4. Ask a question"],
  ["writes", "5. Let Cortex make changes"],
  ["disconnect", "Disconnecting"],
  ["troubleshooting", "Troubleshooting"],
  ["self-host", "Running your own"],
];

export default function GuidePage() {
  return (
    <DocPage
      title="Setup guide"
      toc={toc}
      intro="From signing in to your first cited answer in about five minutes. Every step is a click; the only thing you copy is your OpenAI key."
    >
      <Section id="sign-in" title="1. Sign in">
        <p>
          Go to <Link href="/login/sign-in">Sign in</Link> and choose one:
        </p>
        <List>
          <li><strong>Continue with Google</strong>: one click, nothing to remember.</li>
          <li><strong>Email and password</strong>: choose <strong>Create account</strong>, and Cortex emails you a link to set your password. The link works for one hour. If you forget your password later, use <strong>Email me a link to set a password</strong>.</li>
        </List>
      </Section>

      <Section id="key" title="2. Add your OpenAI key">
        <p>Cortex answers with your own OpenAI key, so the cost goes to your OpenAI account and nobody else&rsquo;s.</p>
        <Steps>
          <li>Open <a href="https://platform.openai.com/api-keys" target="_blank" rel="noreferrer">platform.openai.com/api-keys</a> and click <strong>Create new secret key</strong>. Copy it; it starts with <code>sk-</code>.</li>
          <li>In Cortex, open <Link href="/settings">Settings</Link>, paste it under <strong>LLM API key</strong>, and save.</li>
        </Steps>
        <p>Cortex checks the key with OpenAI before storing it, encrypts it, and only ever shows its last four characters.</p>
        <Note>Tip: set a monthly budget in your OpenAI account under Settings → Limits, so a busy day can never surprise you.</Note>
      </Section>

      <Section id="sources" title="3. Choose what Cortex reads">
        <p>Open <Link href="/connections">Connections</Link>. You have two options:</p>
        <List>
          <li><strong>Try the demo workspace</strong>: turn on <strong>Use demo workspace</strong> to ask questions about a made-up company mid-launch. It is read-only, and good for seeing how Cortex works before connecting anything real.</li>
          <li><strong>Connect your own tools</strong>: any of Jira, Notion and Gmail, as described below. Once something of yours is connected, Cortex searches only your tools, never the demo.</li>
        </List>
      </Section>

      <Section id="jira" title="Connect Jira">
        <Steps>
          <li>On Connections, click <strong>Connect Jira</strong>.</li>
          <li>Sign in to Atlassian if asked.</li>
          <li>Under <strong>Use app on</strong>, pick your Jira site, for example <code>your-team.atlassian.net</code>.</li>
          <li>Click <strong>Accept</strong>. You land back on Connections with Jira connected.</li>
        </Steps>
        <p>Cortex sees what your Jira account can see on that site, nothing more. It shows only the site address on the card; it does not keep your name or email from Atlassian.</p>
        <H3>Prefer an API token?</H3>
        <p>
          Under the button, open <strong>Use an API token instead</strong>. Create a token at{" "}
          <a href="https://id.atlassian.com/manage-profile/security/api-tokens" target="_blank" rel="noreferrer">id.atlassian.com → Security → API tokens</a>, then enter your site URL, your Atlassian email and the token. Cortex checks it against your site before saving.
        </p>
      </Section>

      <Section id="notion" title="Connect Notion">
        <Steps>
          <li>On Connections, click <strong>Connect Notion</strong>.</li>
          <li>Pick the workspace, then click <strong>Select pages</strong>.</li>
          <li>Tick the pages and databases Cortex may read. Choosing a parent page includes everything under it, so picking your team&rsquo;s top-level page is usually enough.</li>
          <li>Click <strong>Allow access</strong>. You land back on Connections with Notion connected.</li>
        </Steps>
        <Note>Cortex sees only the pages you selected. To add more later, click <strong>Reconnect Notion</strong> and select them, or open the page in Notion, click ••• → Connections, and add Cortex.</Note>
        <H3>Prefer an integration token?</H3>
        <p>
          Open <strong>Use an integration token instead</strong>. Create an internal integration at{" "}
          <a href="https://www.notion.so/profile/integrations" target="_blank" rel="noreferrer">notion.so/profile/integrations</a>, copy its secret (<code>ntn_…</code>), paste it, and then share each page with the integration from the page&rsquo;s ••• → Connections menu.
        </p>
      </Section>

      <Section id="gmail" title="Connect Gmail">
        <Steps>
          <li>On Connections, click <strong>Connect Gmail</strong>.</li>
          <li>Choose your Google account.</li>
          <li>Allow Cortex to <strong>read your email</strong>. That is the only permission asked for at this point; Cortex cannot send anything.</li>
        </Steps>
        <Note>
          The hosted Cortex is still in Google&rsquo;s review for Gmail access, so Google allows only approved test accounts for now. If you see &ldquo;Access blocked&rdquo;, ask to be added through the{" "}
          <a href={CONTACT_URL} target="_blank" rel="noreferrer">issue tracker</a>. Approved accounts may see &ldquo;Google hasn&rsquo;t verified this app&rdquo;; click <strong>Continue</strong>.
        </Note>
      </Section>

      <Section id="ask" title="4. Ask a question">
        <p>Go to <Link href="/">Chat</Link> and ask what you would ask a teammate who has read everything:</p>
        <List>
          <li>&ldquo;Why did the launch date move, and who decided?&rdquo;</li>
          <li>&ldquo;What is still blocking the payments epic?&rdquo;</li>
          <li>&ldquo;Summarize what the customer said about pricing last week.&rdquo;</li>
        </List>
        <p>While it works, the <strong>trace</strong> shows each search and each document it opens. Every claim in the answer has a numbered <strong>citation</strong>; click one to open the source. Follow-up questions stay in the same conversation, and your conversations are in the sidebar when you come back.</p>
      </Section>

      <Section id="writes" title="5. Let Cortex make changes (optional)">
        <p>Cortex starts out read-only. To let it propose changes for a source, click <strong>Allow changes</strong> on that source&rsquo;s card.</p>
        <List>
          <li><strong>Jira</strong>: create issues, edit fields, comment and move issues through the workflow, as your account. Cortex first checks your account has permission on the site.</li>
          <li><strong>Notion</strong>: create pages and add to existing ones it can see. It never deletes or rewrites existing content.</li>
          <li><strong>Gmail</strong>: send email as you. Google asks you separately for send permission when you turn this on.</li>
        </List>
        <p>
          When Cortex wants to make a change, an <strong>approval card</strong> appears in the chat showing exactly what it will do. Click <strong>Approve</strong> to carry it out, or <strong>Decline…</strong> and say why; Cortex is told your reason, so it can answer without that change. Some proposals can be edited before you approve. Anything not decided within 24 hours expires. Every proposal and decision is listed on the <Link href="/actions">Actions</Link> page.
        </p>
      </Section>

      <Section id="disconnect" title="Disconnecting">
        <p>Click <strong>Disconnect</strong> on a source&rsquo;s card; Cortex deletes its stored credentials straight away. To also remove Cortex from the other side:</p>
        <List>
          <li>Google: <a href="https://myaccount.google.com/permissions" target="_blank" rel="noreferrer">myaccount.google.com/permissions</a></li>
          <li>Atlassian: <a href="https://id.atlassian.com/manage-profile/apps" target="_blank" rel="noreferrer">id.atlassian.com/manage-profile/apps</a></li>
          <li>Notion: Settings → Connections, then remove Cortex.</li>
        </List>
      </Section>

      <Section id="troubleshooting" title="Troubleshooting">
        <List>
          <li><strong>&ldquo;Needs reconnecting&rdquo; on a card.</strong> The access was revoked or expired at the source. Click Reconnect; your history is kept.</li>
          <li><strong>Chat asks for a key.</strong> Add your OpenAI key in <Link href="/settings">Settings</Link>. If you added one and it still asks, the key may have been revoked or run out of credit on OpenAI&rsquo;s side.</li>
          <li><strong>&ldquo;No Jira site&rdquo; after connecting.</strong> The Atlassian account has no Jira, or a non-Jira site was picked. Try again and pick your Jira site.</li>
          <li><strong>&ldquo;Took too long or was started in another tab&rdquo;.</strong> Each sign-in is valid for 10 minutes in the tab that started it. Click Connect again.</li>
          <li><strong>A Notion page never shows up in answers.</strong> It was not selected. Reconnect Notion and select it.</li>
          <li><strong>The first answer of the day is slow.</strong> The free server sleeps when idle and takes up to a minute to wake.</li>
        </List>
        <p>Still stuck? Open an issue on the <a href={CONTACT_URL} target="_blank" rel="noreferrer">issue tracker</a>, without pasting keys or private content.</p>
      </Section>

      <Section id="self-host" title="Running your own">
        <p>
          Cortex is open source. To run it on your own machine or servers, follow{" "}
          <a href={`${REPO}/blob/main/docs/setup.md`} target="_blank" rel="noreferrer">docs/setup.md</a> for the credentials and{" "}
          <a href={`${REPO}/blob/main/docs/deploy.md`} target="_blank" rel="noreferrer">docs/deploy.md</a> for hosting.
        </p>
      </Section>
    </DocPage>
  );
}
