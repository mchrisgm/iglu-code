from fastapi import FastAPI

app = FastAPI(title="{{project}}")


@app.get("/health")
def health():
    return {"status": "ok"}
