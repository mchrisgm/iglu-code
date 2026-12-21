\name{igluaddin}
\alias{igluaddin}
\alias{igloo_info}
\alias{insert_data_snippet}
\alias{finish}
\alias{tutorial_done}
\alias{data_connect}
\title{Iglu inside RStudio}
\description{
RStudio addins for an Iglu igloo (Addins menu): \bold{Insert data snippet} inserts
code that reads one of the igloo's data sources, and \bold{Finish} opens the
igloo's Finish dialog in Iglu, where saving happens. Both read the igloo agent's
local socket. \code{tutorial_done} ticks a step of the R Markdown tutorials in
\file{~/tutorials}, so Iglu's learning centre shows it, and \code{data_connect}
connects to an attached SQL data source with DBI and odbc, signed in through
\command{iglu-data}.
}
\usage{
igloo_info(socket = Sys.getenv("IGLU_AGENT_SOCKET", "/run/iglu/agent.sock"))
insert_data_snippet(info = igloo_info(), choose = utils::select.list,
                    insert = function(text) rstudioapi::insertText(text = text))
finish(info = igloo_info(), open = utils::browseURL)
tutorial_done(step, socket = Sys.getenv("IGLU_AGENT_SOCKET", "/run/iglu/agent.sock"))
data_connect(source)
}
\arguments{
  \item{socket}{Path of the agent's socket.}
  \item{info}{What the agent knows about the igloo, as \code{igloo_info()} returns it.}
  \item{choose}{Asks which source when several have an R snippet.}
  \item{insert}{Inserts the snippet at the cursor.}
  \item{open}{Opens a URL in the browser.}
  \item{step}{A tutorial step, such as \code{"demo-data"}.}
  \item{source}{A data source's name, such as \code{"demo-market-data"}.}
}
\value{
\code{igloo_info} returns a list, or \code{NULL} until Iglu has told the agent
about the igloo. The addins return the chosen source or the opened URL, invisibly.
}
