// Private details: the form, for the person themself and for whoever keeps
// HR records.
import { Text } from "./parts";
import type { PrivateInput } from "./staff";

export function PrivateFields({
  v,
  set,
  hr,
}: {
  v: PrivateInput;
  set: (change: Partial<PrivateInput>) => void;
  /** hr also writes the notes. */
  hr?: boolean;
}) {
  const bank = (change: Partial<PrivateInput["bank"]>) =>
    set({ bank: { ...v.bank, ...change } });
  return (
    <>
      <Text
        label="Home Address"
        rows={3}
        max={400}
        value={v.address}
        onChange={(address) => set({ address })}
      />
      <div className="form-grid">
        <Text
          label="Private Email"
          type="email"
          max={254}
          value={v.email}
          onChange={(email) => set({ email })}
        />
        <Text
          label="Private Phone"
          type="tel"
          max={60}
          value={v.phone}
          onChange={(phone) => set({ phone })}
        />
        <Text
          label="Birthday"
          type="date"
          value={v.birthday}
          onChange={(birthday) => set({ birthday })}
        />
        <Text
          label="Social Insurance or Tax Number"
          max={60}
          value={v.idNumber}
          onChange={(idNumber) => set({ idNumber })}
        />
      </div>
      <fieldset className="bz-steps">
        <legend>Whom to Call in an Emergency</legend>
        <div className="form-grid">
          <Text
            label="Name"
            value={v.emergencyName}
            onChange={(emergencyName) => set({ emergencyName })}
          />
          <Text
            label="Who They Are"
            placeholder="Partner"
            value={v.emergencyRelation}
            onChange={(emergencyRelation) => set({ emergencyRelation })}
          />
          <Text
            label="Their Phone"
            type="tel"
            max={60}
            value={v.emergencyPhone}
            onChange={(emergencyPhone) => set({ emergencyPhone })}
          />
        </div>
      </fieldset>
      <fieldset className="bz-steps">
        <legend>Bank Account for Pay</legend>
        <p className="muted small">
          A new account counts once a second person has checked it.
        </p>
        <div className="form-grid">
          <Text
            label="Account Holder"
            value={v.bank.holder}
            onChange={(holder) => bank({ holder })}
          />
          <Text
            label="Bank"
            value={v.bank.name}
            onChange={(name) => bank({ name })}
          />
          <Text
            label="Account Number"
            max={80}
            value={v.bank.number}
            onChange={(number) => bank({ number })}
          />
        </div>
      </fieldset>
      {hr && (
        <Text
          label="Notes"
          rows={3}
          max={4000}
          hint="The person can read these."
          value={v.notes}
          onChange={(notes) => set({ notes })}
        />
      )}
    </>
  );
}
