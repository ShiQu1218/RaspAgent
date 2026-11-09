import { fill, useI18n } from "../../i18n";
import { ListGroup, ListRow } from "../../ui/primitives";
import type { Schemas } from "./data";

/** Only an https peer URL becomes a link; anything else could run script. */
export const peerAssistantLink = (peer: Schemas["Peer"], agentId: string) => (peer.url.startsWith("https://") ? `${peer.url}/#/?agent=${encodeURIComponent(agentId)}` : null);

export const peersWithAssistants = (peers: Schemas["Peer"][]) => peers.filter((peer) => peer.topology?.assistants.length);

/** Assistants live on the node that runs them, so choosing one opens that node's page instead of starting work here. */
export function PeerAssistants({ peers }: { peers: Schemas["Peer"][] }) {
  const { t } = useI18n();
  return <>{peersWithAssistants(peers).map((peer) => <div key={peer.dnsName} className="choice-list"><ListGroup title={fill(t.work.onPeer, { name: peer.name })}>
    {peer.topology!.assistants.map((agent) => {
      const online = peer.state === "online";
      return <ListRow key={agent.id} testId="peer-agent-choice" label={agent.name} detail={online ? peer.name : t.work.peerOff} href={online ? peerAssistantLink(peer, agent.id) ?? undefined : undefined} />;
    })}
  </ListGroup></div>)}</>;
}
