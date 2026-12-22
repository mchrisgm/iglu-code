from fastapi import FastAPI, HTTPException

app = FastAPI(title="{{project}}")

GREETINGS = {"en": "Hello", "fr": "Bonjour", "es": "Hola"}


@app.get("/greet/{name}")
def greet(name: str, lang: str = "en"):
    if lang not in GREETINGS:
        raise HTTPException(status_code=404, detail="unknown language")
    return {"message": f"{GREETINGS[lang]}, {name}"}
