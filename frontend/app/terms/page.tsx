import type { Metadata } from "next";
import Link from "next/link";

import { CONTACT_URL, DocPage, List, REPO, Section } from "@/components/docs/DocPage";

export const metadata: Metadata = {
  title: "Terms of Service · Crossread",
  description: "The rules for using the hosted Crossread, in plain words.",
};

const toc: [string, string][] = [
  ["agreement", "Agreement"],
  ["service", "The service"],
  ["account", "Your account"],
  ["your-data", "Your data and tools"],
  ["costs", "Your OpenAI key and costs"],
  ["answers", "AI answers"],
  ["changes-to-tools", "Changes to your tools"],
  ["acceptable-use", "Acceptable use"],
  ["availability", "Availability"],
  ["warranty", "No warranty"],
  ["liability", "Limitation of liability"],
  ["ending", "Ending your use"],
  ["updates", "Changes to these terms"],
];

export default function TermsPage() {
  return (
    <DocPage
      title="Terms of Service"
      updated="December 11, 2026"
      toc={toc}
      intro={<>The rules for using the hosted Crossread, in plain words. Please read them alongside the <Link href="/privacy" className="text-foreground underline underline-offset-4">Privacy Policy</Link>.</>}
    >
      <Section id="agreement" title="Agreement">
        <p>By creating an account or using Crossread at cortex-seven-flax.vercel.app, you agree to these terms. If you use it on behalf of a company, you confirm you are allowed to agree for that company. If you do not agree, do not use Crossread.</p>
      </Section>

      <Section id="service" title="The service">
        <p>Crossread is an assistant that answers questions from your Jira, Notion and Gmail, cites the sources behind every claim, and can propose changes to those tools that you then approve or decline. The hosted version is a free, independent project; it is not made by, endorsed by or affiliated with Atlassian, Notion, Google or OpenAI.</p>
        <p>The source code is public on <a href={REPO} target="_blank" rel="noreferrer">GitHub</a>. These terms cover the hosted service, not the code; the code comes with its own license in the repository.</p>
      </Section>

      <Section id="account" title="Your account">
        <List>
          <li>You must be at least 16 and give a real email address you control.</li>
          <li>Keep your password and your devices secure. You are responsible for what happens under your account.</li>
          <li>Tell us through the <a href={CONTACT_URL} target="_blank" rel="noreferrer">issue tracker</a> if you think your account has been misused (without posting anything private).</li>
        </List>
      </Section>

      <Section id="your-data" title="Your data and tools">
        <List>
          <li>Your data stays yours. Crossread uses it only to provide the service, as described in the <Link href="/privacy">Privacy Policy</Link>.</li>
          <li>Only connect accounts, sites, workspaces and mailboxes <strong>you are allowed to connect</strong>. If they belong to your employer, make sure that is permitted.</li>
          <li>Your use of Jira, Notion, Gmail and OpenAI through Crossread is still governed by their own terms. Crossread acts only with the access you grant, and you can revoke it at any time.</li>
        </List>
      </Section>

      <Section id="costs" title="Your OpenAI key and costs">
        <p>Crossread answers with your own OpenAI API key. Every question uses tokens on that key, and <strong>OpenAI bills you for them</strong>, not Crossread. You are responsible for that spend and for keeping a spending limit on your OpenAI account if you want one. Crossread limits how many questions an account can ask per hour, but it cannot see or cap your OpenAI bill.</p>
      </Section>

      <Section id="answers" title="AI answers">
        <p>Answers are produced by an AI model and <strong>can be wrong, incomplete or out of date</strong>, even when they cite sources. Check the cited sources before relying on an answer for anything important. Crossread is not legal, financial, medical or other professional advice.</p>
      </Section>

      <Section id="changes-to-tools" title="Changes to your tools">
        <p>When writes are turned on for a source, Crossread can <strong>propose</strong> a change: a Jira issue, comment or status change, a Notion page or addition, or an email. Nothing happens until you approve that specific proposal. <strong>Once you approve, the change is made as you</strong>, under your account, and you are responsible for it just as if you had made it yourself. Read each proposal before approving.</p>
      </Section>

      <Section id="acceptable-use" title="Acceptable use">
        <p>Do not use Crossread to:</p>
        <List>
          <li>break the law, or infringe anyone&rsquo;s rights or privacy;</li>
          <li>send spam or unsolicited email, or harass anyone;</li>
          <li>access data you are not authorized to access;</li>
          <li>attack, overload, probe or reverse-engineer the hosted service, or get around its limits;</li>
          <li>resell or repackage the hosted service.</li>
        </List>
        <p>Accounts that do may be suspended or removed.</p>
      </Section>

      <Section id="availability" title="Availability">
        <p>The hosted Crossread is free and runs on free hosting tiers. It may be slow to wake up, unavailable at times, changed, or shut down, with or without notice. There is no uptime guarantee. If you depend on it, you can run your own copy from the source code.</p>
      </Section>

      <Section id="warranty" title="No warranty">
        <p>Crossread is provided <strong>&ldquo;as is&rdquo; and &ldquo;as available&rdquo;</strong>, without warranties of any kind, express or implied, including fitness for a particular purpose, accuracy and non-infringement, to the fullest extent the law allows.</p>
      </Section>

      <Section id="liability" title="Limitation of liability">
        <p>To the fullest extent the law allows, the people behind Crossread are not liable for any indirect, incidental or consequential loss, or for lost data, profits or business, arising from your use of Crossread, including from an AI answer or a change you approved. Where liability cannot be excluded, it is limited to the amount you paid to use the hosted Crossread, which is zero.</p>
      </Section>

      <Section id="ending" title="Ending your use">
        <p>You can stop using Crossread at any time: disconnect your sources, remove your key, and ask for your account to be deleted as the <Link href="/privacy#choices">Privacy Policy</Link> describes. Access may be suspended or ended for anyone who breaks these terms.</p>
      </Section>

      <Section id="updates" title="Changes to these terms">
        <p>These terms may change. The date at the top will change with them, and continuing to use Crossread after that means you accept the new version. Questions go to the <a href={CONTACT_URL} target="_blank" rel="noreferrer">issue tracker</a>.</p>
      </Section>
    </DocPage>
  );
}
