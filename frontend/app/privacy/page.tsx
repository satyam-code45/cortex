import type { Metadata } from "next";
import Link from "next/link";

import { CONTACT_URL, DocPage, H3, List, Note, REPO, Section } from "@/components/docs/DocPage";

export const metadata: Metadata = {
  title: "Privacy Policy · Crossread",
  description: "What Crossread stores, why, who else sees it, and how to delete it.",
};

// Every statement here is meant to be checkable against the code: what the
// tables hold, what is encrypted, what is sent where. Change the code, change
// this page.

const toc: [string, string][] = [
  ["summary", "The short version"],
  ["collect", "What Crossread stores"],
  ["not", "What Crossread does not do"],
  ["use", "How it is used"],
  ["third-parties", "Who else sees it"],
  ["google", "Google user data"],
  ["retention", "How long it is kept"],
  ["security", "Security"],
  ["choices", "Your choices"],
  ["children", "Children"],
  ["changes", "Changes and contact"],
];

export default function PrivacyPage() {
  return (
    <DocPage
      title="Privacy Policy"
      updated="December 11, 2026"
      toc={toc}
      intro={
        <>
          This covers the hosted Crossread at <strong className="text-foreground">cortex-seven-flax.vercel.app</strong>.
          Crossread is open source; a copy someone else runs is theirs, and their policy applies to it.
        </>
      }
    >
      <Section id="summary" title="The short version">
        <List>
          <li>Crossread reads your Jira, Notion and Gmail <strong>live, when you ask a question</strong>. It does not copy your workspace into its own database or search index.</li>
          <li>Your OpenAI key and every connection credential are <strong>encrypted</strong> before they are stored, and never shown back to you or anyone else.</li>
          <li>Your questions, the parts of your tools that answer them, and the answers are sent to <strong>OpenAI, on your own key</strong>, because that is how an answer is produced.</li>
          <li>Crossread <strong>never changes anything</strong> in your tools without you approving that specific change.</li>
          <li>No ads, no analytics trackers, no selling or sharing of your data, and nothing is used to train models.</li>
        </List>
      </Section>

      <Section id="collect" title="What Crossread stores">
        <H3>Your account</H3>
        <List>
          <li>Your <strong>email address</strong>.</li>
          <li>If you sign in with Google: your <strong>name, profile picture and Google account ID</strong>, which Google shares when you sign in.</li>
          <li>If you use a password: a <strong>salted hash</strong> of it (PBKDF2-SHA256), never the password itself.</li>
        </List>

        <H3>Your keys and connections</H3>
        <List>
          <li>Your <strong>OpenAI API key</strong>, encrypted (AES-256-GCM). Only its last four characters are ever shown.</li>
          <li><strong>Jira</strong>: your site address, and either the sign-in token from &ldquo;Connect Jira&rdquo; or the email and API token you pasted. Connections made with the button keep no name or email.</li>
          <li><strong>Notion</strong>: the access token for the pages you shared, and the workspace and integration names.</li>
          <li><strong>Gmail</strong>: a refresh token, your mailbox address, and which permissions you granted.</li>
        </List>
        <p>Tokens are encrypted the same way as your OpenAI key. The names and addresses are kept so the Connections page can show what is connected.</p>

        <H3>Your conversations</H3>
        <List>
          <li>Your <strong>questions and Crossread&rsquo;s answers</strong>, grouped into conversations.</li>
          <li>For each answer, a <strong>trace</strong>: which tools were called and with what search terms, a short summary of what each returned, and the <strong>sources cited</strong> (title, link and a short excerpt). This is what powers citations and the trace view.</li>
          <li>Token counts and timings for each model call. Not the prompts themselves.</li>
          <li>Changes Crossread <strong>proposed</strong> (a new issue, a comment, an email), and whether you approved or declined them.</li>
        </List>

        <H3>Cookies and your browser</H3>
        <List>
          <li>One sign-in cookie, <code>cortex_session</code>, which lasts 30 days. Only a hash of it is kept on the server, so a database leak would not let anyone sign in as you.</li>
          <li>Short-lived cookies (10 minutes) that protect the sign-in and connect flows from forgery.</li>
          <li>Your light or dark theme choice, in your browser&rsquo;s local storage.</li>
        </List>

        <H3>Server logs</H3>
        <p>The server logs each request&rsquo;s path, status and timing. Logs never contain keys, tokens or passwords. The hosting providers below may also record your IP address, as any web host does.</p>
      </Section>

      <Section id="not" title="What Crossread does not do">
        <List>
          <li>It does not crawl or mirror your Jira, Notion or Gmail. Each question fetches only what that question needs.</li>
          <li>It does not read or write anything outside what you connected: the Jira site you picked, the Notion pages you shared, the mailbox you signed in with.</li>
          <li>It does not send email, create issues or edit pages on its own. Every change waits for your approval, and proposals expire after 24 hours.</li>
          <li>It does not sell, rent or share your data for advertising, and it does not use your data to train AI models.</li>
        </List>
      </Section>

      <Section id="use" title="How it is used">
        <p>Only to run the product for you: to sign you in, answer your questions with citations, show you how an answer was reached, and carry out changes you approved. The traces also help find and fix bugs when something goes wrong.</p>
      </Section>

      <Section id="third-parties" title="Who else sees it">
        <p>Crossread relies on these services. Each handles data only as needed for its part:</p>
        <List>
          <li><strong>OpenAI</strong> receives your question, the excerpts from your tools that answer it, and the conversation so far, sent with your own API key. OpenAI&rsquo;s own terms and privacy policy apply, and its API does not train on this data by default.</li>
          <li><strong>Atlassian, Notion and Google</strong> are where your data already lives. Crossread calls their APIs with the access you granted.</li>
          <li><strong>Vercel</strong> hosts the website, <strong>Render</strong> hosts the API server, and <strong>Neon</strong> hosts the database.</li>
          <li>An <strong>email provider</strong> delivers sign-up and password-reset links.</li>
        </List>
        <p>Data is shared with no one else, except where the law requires it.</p>
      </Section>

      <Section id="google" title="Google user data">
        <p>
          Crossread&rsquo;s use and transfer of information received from Google APIs adheres to the{" "}
          <a href="https://developers.google.com/terms/api-services-user-data-policy" target="_blank" rel="noreferrer">Google API Services User Data Policy</a>, including the Limited Use requirements.
        </p>
        <List>
          <li>Gmail is read only to answer the question you asked, and only the messages that question needs.</li>
          <li>Email is sent only after you approve that specific email, and only if you granted send permission.</li>
          <li>Gmail data is not used for ads, not sold, and not used to train AI models. Nobody reads it, except where you ask for that, it is needed for security, or the law requires it.</li>
        </List>
      </Section>

      <Section id="retention" title="How long it is kept">
        <List>
          <li><strong>Disconnecting</strong> a source deletes its stored credentials straight away.</li>
          <li><strong>Removing</strong> your OpenAI key in Settings deletes it straight away.</li>
          <li><strong>Sign-in sessions</strong> expire after 30 days, or when you log out.</li>
          <li><strong>Conversations, traces and approval records</strong> are kept while your account exists, so your history is there when you come back.</li>
          <li><strong>Your account</strong> and everything in it are deleted when you ask (see below).</li>
        </List>
      </Section>

      <Section id="security" title="Security">
        <p>Keys and tokens are encrypted at rest, and passwords and session tokens are stored only as hashes. All traffic uses HTTPS. Changes to your tools require your approval. No system is perfectly secure, but these measures limit what anyone could do with a copy of the database.</p>
      </Section>

      <Section id="choices" title="Your choices">
        <List>
          <li><strong>See what is connected</strong> on the <Link href="/connections">Connections</Link> page, and disconnect anything there.</li>
          <li>
            <strong>Revoke access at the source</strong> too, if you like:{" "}
            <a href="https://myaccount.google.com/permissions" target="_blank" rel="noreferrer">Google</a>,{" "}
            <a href="https://id.atlassian.com/manage-profile/apps" target="_blank" rel="noreferrer">Atlassian</a>, or in Notion under Settings → Connections.
          </li>
          <li><strong>Get a copy of your data, or have your account deleted.</strong> There is no self-serve button yet, so open a request and it will be handled within 30 days.</li>
        </List>
        <Note>
          To ask for a copy or a deletion, open an issue at <a href={CONTACT_URL} target="_blank" rel="noreferrer">github.com/satyam-code45/crossread/issues</a> with the
          title &ldquo;Data request&rdquo;. Don&rsquo;t include your email address in a public issue; just say you want to be contacted, and you will be asked for it privately.
        </Note>
      </Section>

      <Section id="children" title="Children">
        <p>Crossread is a work tool and is not meant for anyone under 16. If you believe a child has created an account, ask for it to be deleted as described above.</p>
      </Section>

      <Section id="changes" title="Changes and contact">
        <p>If this policy changes, the date at the top changes with it, and anything significant is announced in the <a href={REPO} target="_blank" rel="noreferrer">project repository</a>. Questions go to the <a href={CONTACT_URL} target="_blank" rel="noreferrer">issue tracker</a>.</p>
      </Section>
    </DocPage>
  );
}
