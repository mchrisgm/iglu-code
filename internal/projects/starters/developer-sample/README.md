# {{project}}: developer sample

A small API with tests and a docs page. This walkthrough takes about 15 minutes.

## 1. Set up and test

```sh
uv sync
uv run pytest
```

## 2. Run the API

```sh
uv run uvicorn app.main:app --port 8000 --reload
```

In another terminal, `curl localhost:8000/greet/Sam`.

## 3. Make a change

Add a language to `GREETINGS` in `app/main.py`, add a test for it in
`tests/test_greet.py`, and run the tests again.

## 4. Host the docs page

`docs/index.html` describes the API. Serve it:

```sh
uv run python -m http.server 8001 --bind 127.0.0.1 --directory docs
```

Then, in Iglu, open this igloo's page, choose the Hosting tab and add a site on
port 8001. If your policies do not allow hosting, the tab says so and you can
stop here.

## 5. Save your work

Commit and push, then choose Finish on the Dashboard.

Started by {{owner_name}} in {{year}} from an Iglu sample.
