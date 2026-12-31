// Advertising's Brands (#Advertising%20brands): how each brand looks and
// sounds, what it sells and who its ads speak to (docs/ADVERTISING.md).
import { useState } from "react";
import { Plus } from "lucide-react";
import { useList } from "../../lib/liststate";
import { ListState } from "../../components/ListState";
import { Empty, Field, SectionTitle, TableWrap } from "../../components/ui";
import { Facts, Panel } from "../../components/workspace";
import { listOf, many, pageHash } from "./model";
import {
  AssetPicker,
  EditDialog,
  Text,
  Thumb,
  Tick,
  blank,
  maxAge,
  removeKept,
  saveKept,
  useAddress,
  useMe,
} from "./parts";
import type { Brand, Product, Profile } from "./types";
import "./advertising.css";

const newBrand: Brand = {
  ...blank,
  name: "",
  main: "#12506b",
  second: "#e8653a",
  accent: "#f2b632",
  font: "",
  logo: "",
  voice: "",
  never: [],
  smallPrint: "",
};
const newProduct: Product = {
  ...blank,
  brandId: "",
  name: "",
  description: "",
  link: "",
  pictures: [],
};
const newProfile: Profile = {
  ...blank,
  name: "",
  brands: [],
  who: "",
  problem: "",
  goal: "",
};

export default function AdvertisingBrands() {
  const at = useAddress("brands"),
    me = useMe(),
    may = me.may("creator");
  const read = useList<Brand[]>("/advertising/brands", { maxAge }),
    products = useList<Product[]>("/advertising/products", { maxAge }),
    profiles = useList<Profile[]>("/advertising/profiles", { maxAge });
  const brands = read.data ?? [],
    b = brands.find((x) => x.id === at.get("brand")) ?? brands[0];
  const [brand, setBrand] = useState<Brand | null>(null),
    [product, setProduct] = useState<Product | null>(null),
    [profile, setProfile] = useState<Profile | null>(null);
  const mine = (products.data ?? []).filter((p) => p.brandId === b?.id),
    people = (profiles.data ?? []).filter(
      (p) => !p.brands.length || p.brands.includes(b?.id ?? ""),
    );
  return (
    <>
      <SectionTitle
        helpDoc="advertising"
        eyebrow="ADVERTISING"
        title={b?.name ?? "Brands"}
        description="Used by Create Ads, Ad Remix, Video Ads and the campaign builder."
        action={
          <div className="ad-actions">
            {brands.length > 1 && (
              <select
                aria-label="Brand"
                value={b?.id}
                onChange={(e) => at.set({ brand: e.target.value })}
              >
                {brands.map((x) => (
                  <option key={x.id} value={x.id}>
                    {x.name}
                  </option>
                ))}
              </select>
            )}
            {may && (
              <button
                type="button"
                className={brands.length ? undefined : "primary"}
                onClick={() => setBrand(newBrand)}
              >
                <Plus size={16} aria-hidden="true" />
                New Brand
              </button>
            )}
          </div>
        }
      />
      <ListState
        read={read}
        loading="Loading brands…"
        empty={
          <Empty title="No Brands Yet">
            Add one with its colors, voice and products. Every ad made here
            follows it.
          </Empty>
        }
      >
        {b && (
          <div className="ad-stack">
            <div className="ad-half">
              <Panel
                title="Look"
                action={
                  may && (
                    <button type="button" onClick={() => setBrand(b)}>
                      Edit Brand
                    </button>
                  )
                }
              >
                <ul className="ad-swatches">
                  {(
                    [
                      ["Main", b.main],
                      ["Second", b.second],
                      ["Accent", b.accent],
                    ] as const
                  ).map(([name, color]) => (
                    <li key={name}>
                      <i style={{ background: color }} aria-hidden="true" />
                      {name}
                      <small className="mono">{color}</small>
                    </li>
                  ))}
                  <li>
                    {b.logo ? (
                      <Thumb id={b.logo} alt={b.name + " logo"} />
                    ) : (
                      <i className="none" aria-hidden="true" />
                    )}
                    Logo
                    <small>{b.logo ? "Set" : "None yet"}</small>
                  </li>
                </ul>
                <Facts items={[["Font", b.font || "Lexend"]]} />
              </Panel>
              <Panel title="Voice">
                <Facts
                  items={[
                    ["How It Sounds", b.voice || "Not said yet"],
                    ["Never Say", b.never.join(", ") || "Nothing listed"],
                    ["Always Add to Offers", b.smallPrint || "Nothing"],
                  ]}
                />
              </Panel>
            </div>
            <Panel
              title="Products"
              meta={many(mine.length, "product")}
              flush
              action={
                may && (
                  <button
                    type="button"
                    onClick={() => setProduct({ ...newProduct, brandId: b.id })}
                  >
                    <Plus size={16} aria-hidden="true" />
                    Add Product
                  </button>
                )
              }
            >
              {mine.length === 0 ? (
                <Empty title="No Products Yet">
                  A product's own pictures keep it looking as it is.
                </Empty>
              ) : (
                <TableWrap label="Products" className="ad-table">
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Product</th>
                        <th scope="col">Description</th>
                        <th scope="col">Pictures</th>
                        <th scope="col">Link</th>
                        <th scope="col">
                          <span className="sr-only">Actions</span>
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {mine.map((p) => (
                        <tr key={p.id}>
                          <th scope="row">
                            <span className="ad-open">
                              {p.pictures[0] && (
                                <Thumb id={p.pictures[0]} alt="" />
                              )}
                              {p.name}
                            </span>
                          </th>
                          <td>{p.description}</td>
                          <td>{p.pictures.length}</td>
                          <td className="ad-address">{p.link}</td>
                          <td>
                            {may && (
                              <button
                                type="button"
                                aria-label={"Edit " + p.name}
                                onClick={() => setProduct(p)}
                              >
                                Edit
                              </button>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </TableWrap>
              )}
            </Panel>
            <Panel
              title="Customer Profiles"
              detail="Who the ads speak to"
              flush
              action={
                may && (
                  <button
                    type="button"
                    onClick={() =>
                      setProfile({ ...newProfile, brands: [b.id] })
                    }
                  >
                    <Plus size={16} aria-hidden="true" />
                    Add Profile
                  </button>
                )
              }
            >
              {people.length === 0 ? (
                <Empty title="No Profiles Yet">
                  Say who a brand speaks to, their problem and what they want.
                </Empty>
              ) : (
                <TableWrap label="Customer profiles" className="ad-table">
                  <table>
                    <thead>
                      <tr>
                        <th scope="col">Profile</th>
                        <th scope="col">Who</th>
                        <th scope="col">Problem</th>
                        <th scope="col">Goal</th>
                        <th scope="col">
                          <span className="sr-only">Actions</span>
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {people.map((p) => (
                        <tr key={p.id}>
                          <th scope="row">
                            {p.name}
                            {!p.brands.length && <small>Every brand</small>}
                          </th>
                          <td>{p.who}</td>
                          <td>{p.problem}</td>
                          <td>{p.goal}</td>
                          <td>
                            {may && (
                              <button
                                type="button"
                                aria-label={"Edit " + p.name}
                                onClick={() => setProfile(p)}
                              >
                                Edit
                              </button>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </TableWrap>
              )}
            </Panel>
            <p className="muted small">
              Ready to make something?{" "}
              <a href={pageHash("create")}>Open Create Ads</a>
            </p>
          </div>
        )}
      </ListState>
      {brand && (
        <BrandDialog
          brand={brand}
          onSaved={(id) => at.set({ brand: id })}
          onClose={() => setBrand(null)}
        />
      )}
      {product && (
        <ProductDialog product={product} onClose={() => setProduct(null)} />
      )}
      {profile && (
        <EditDialog
          title={profile.id ? "Edit Profile" : "Add Profile"}
          start={profile}
          save={(v) => saveKept("profiles", v)}
          remove={
            profile.id
              ? {
                  label: "Delete Profile",
                  body: "Ads made for it stay.",
                  run: () => removeKept("profiles", profile.id),
                }
              : undefined
          }
          onClose={() => setProfile(null)}
        >
          {(v, set) => (
            <>
              <Text
                label="Name"
                required
                value={v.name}
                onChange={(name) => set({ name })}
              />
              <Text
                label="Who They Are"
                rows={2}
                max={1000}
                value={v.who}
                onChange={(who) => set({ who })}
              />
              <Text
                label="Their Problem"
                rows={2}
                max={1000}
                value={v.problem}
                onChange={(problem) => set({ problem })}
              />
              <Text
                label="What They Want"
                rows={2}
                max={1000}
                value={v.goal}
                onChange={(goal) => set({ goal })}
              />
              <Tick
                label="For every brand"
                checked={!v.brands.length}
                onChange={(on) => set({ brands: on || !b ? [] : [b.id] })}
              />
            </>
          )}
        </EditDialog>
      )}
    </>
  );
}

function BrandDialog({
  brand,
  onSaved,
  onClose,
}: {
  brand: Brand;
  onSaved: (id: string) => void;
  onClose: () => void;
}) {
  const [never, setNever] = useState(brand.never.join(", ")),
    [logo, setLogo] = useState(brand.logo),
    [picking, setPicking] = useState(false);
  return (
    <>
      <EditDialog
        title={brand.id ? "Edit " + brand.name : "New Brand"}
        medium
        start={brand}
        save={async (v) =>
          onSaved(
            (await saveKept("brands", { ...v, never: listOf(never), logo })).id,
          )
        }
        remove={
          brand.id
            ? {
                label: "Delete Brand",
                body: "Its products are deleted with it. Ads and pictures stay in the library.",
                run: () => removeKept("brands", brand.id),
              }
            : undefined
        }
        onClose={onClose}
      >
        {(v, set) => (
          <>
            <Text
              label="Name"
              required
              max={120}
              value={v.name}
              onChange={(name) => set({ name })}
            />
            <div className="ad-colors">
              {(
                [
                  ["main", "Main Color"],
                  ["second", "Second Color"],
                  ["accent", "Accent Color"],
                ] as const
              ).map(([k, label]) => (
                <Field key={k} label={label}>
                  <input
                    type="color"
                    value={v[k]}
                    onChange={(e) => set({ [k]: e.target.value })}
                  />
                </Field>
              ))}
            </div>
            <div className="form-grid">
              <Text
                label="Font"
                max={100}
                value={v.font}
                placeholder="Lexend"
                onChange={(font) => set({ font })}
              />
              <Field label="Logo">
                <span className="ad-actions">
                  {logo && <Thumb id={logo} alt="Logo" />}
                  <button type="button" onClick={() => setPicking(true)}>
                    {logo ? "Replace" : "Choose"}
                  </button>
                  {logo && (
                    <button type="button" onClick={() => setLogo("")}>
                      Remove
                    </button>
                  )}
                </span>
              </Field>
            </div>
            <Text
              label="How It Sounds"
              rows={3}
              max={2000}
              value={v.voice}
              placeholder="Plain, warm and exact. Says when, where and how much."
              onChange={(voice) => set({ voice })}
            />
            <Text
              label="Never Say"
              max={4000}
              value={never}
              onChange={setNever}
              hint="With commas between them. Checked in every text, by people and AI."
            />
            <Text
              label="Always Add to Offers"
              max={500}
              value={v.smallPrint}
              onChange={(smallPrint) => set({ smallPrint })}
            />
          </>
        )}
      </EditDialog>
      {picking && (
        <AssetPicker
          title="Choose a Logo"
          onPick={([a]) => setLogo(a.id)}
          onClose={() => setPicking(false)}
        />
      )}
    </>
  );
}

function ProductDialog({
  product,
  onClose,
}: {
  product: Product;
  onClose: () => void;
}) {
  const [pictures, setPictures] = useState(product.pictures),
    [picking, setPicking] = useState(false);
  return (
    <>
      <EditDialog
        title={product.id ? "Edit " + product.name : "Add Product"}
        medium
        start={product}
        save={(v) => saveKept("products", { ...v, pictures })}
        remove={
          product.id
            ? {
                label: "Delete Product",
                body: "Ads and pictures of it stay in the library.",
                run: () => removeKept("products", product.id),
              }
            : undefined
        }
        onClose={onClose}
      >
        {(v, set) => (
          <>
            <Text
              label="Name"
              required
              value={v.name}
              onChange={(name) => set({ name })}
            />
            <Text
              label="Description"
              rows={3}
              max={4000}
              value={v.description}
              onChange={(description) => set({ description })}
            />
            <Text
              label="Link"
              type="url"
              max={2000}
              value={v.link}
              onChange={(link) => set({ link })}
              hint="Where its ads lead when nothing else is chosen."
            />
            <Field label="Pictures">
              <span className="ad-actions">
                {pictures.map((id, i) => (
                  <button
                    key={id}
                    type="button"
                    className="ad-pick"
                    title="Remove"
                    aria-label={`Remove picture ${i + 1}`}
                    onClick={() =>
                      setPictures(pictures.filter((x) => x !== id))
                    }
                  >
                    <Thumb id={id} alt="" />
                  </button>
                ))}
                <button type="button" onClick={() => setPicking(true)}>
                  Add Pictures
                </button>
              </span>
            </Field>
          </>
        )}
      </EditDialog>
      {picking && (
        <AssetPicker
          title="Choose Product Pictures"
          most={10}
          chosen={pictures}
          onPick={(list) =>
            setPictures([...pictures, ...list.map((a) => a.id)])
          }
          onClose={() => setPicking(false)}
        />
      )}
    </>
  );
}
