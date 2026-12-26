import { Switch } from '../components'
import { featureNote, groupsOf, type HomeFeature } from './homeView'
import './home.css'

/** The features of home spec §46.1 in groups, each a switch. */
export function FeatureSwitches({ features, off, onChange }: { features: HomeFeature[]; off: string[]; onChange: (off: string[]) => void }) {
  return groupsOf(features).map((g) => (
    <section key={g.name} className="switches" aria-labelledby={`features-${g.name}`}>
      <h2 id={`features-${g.name}`} className="switches__name">
        {g.name}
      </h2>
      <div className="switches__rows">
        {g.features.map((f) => (
          <Switch
            key={f.id}
            label={f.name}
            note={featureNote(f)}
            checked={!off.includes(f.id)}
            onChange={(e) => onChange(e.target.checked ? off.filter((id) => id !== f.id) : [...off, f.id])}
            data-tour={`feature-${f.id}`}
          />
        ))}
      </div>
    </section>
  ))
}
