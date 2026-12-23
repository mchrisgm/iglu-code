import { ticketLines, type RequestTicket } from './ticketView'

/** The ticket of a request, in the firm's ticketing tool (spec §13.5); nothing for a request without one. */
export function Ticket({ ticket }: { ticket?: RequestTicket }) {
  if (!ticket) return null
  const { name, url, note } = ticketLines(ticket)
  return (
    <p className="rows__source rows__wrap" data-tour="request-ticket">
      {url ? (
        <a href={url} target="_blank" rel="noreferrer">
          {name}
        </a>
      ) : (
        name
      )}
      {note && ` · ${note}`}
      {ticket.problem && <span className="notice--error">{` · ${ticket.problem}`}</span>}
    </p>
  )
}
