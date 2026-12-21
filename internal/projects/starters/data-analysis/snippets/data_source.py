"""Read an attached data source (Iglu spec §8.6).

Attach the source to your igloo first; iglu_data asks Iglu for a
short-lived credential each time, so nothing secret is kept in a file.
"""

import iglu_data

SOURCE = "my-source"  # the data source's name, as the igloo lists it

df = iglu_data.read(SOURCE, "select 1 as one")
print(df)
