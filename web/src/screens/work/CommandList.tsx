import type { Command } from "./sessionState";

// Agents can report hundreds of commands; drawing them all would make typing lag on a phone.
const MAX_SHOWN = 40;

interface Props {
  commands: Command[];
  input: string;
  onPick: (name: string) => void;
}

export function CommandList({ commands, input, onPick }: Props) {
  if (!input.startsWith("/") || input.includes(" ")) return null;
  const typed = input.slice(1).toLowerCase();
  const matches = commands.filter((command) => command.name.toLowerCase().includes(typed)).slice(0, MAX_SHOWN);
  if (matches.length === 0) return null;
  return (
    <div className="work-commands" data-testid="command-list">
      {matches.map((command) => (
        <button key={command.name} type="button" className="btn btn-ghost" onClick={() => onPick(command.name)}>
          <span className="mono">/{command.name}</span>
          {command.description && <span className="meta">{command.description}</span>}
        </button>
      ))}
    </div>
  );
}
