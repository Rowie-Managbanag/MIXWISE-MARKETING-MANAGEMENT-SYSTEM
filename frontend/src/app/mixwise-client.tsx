"use client";

import React, { useEffect, useState, type FormEvent, type ReactNode } from "react";

const API = process.env.NEXT_PUBLIC_API_URL || "http://localhost:8080";

type User = {
  id: number;
  name: string;
  username?: string;
  role: string;
  active?: boolean;
};

type Product = {
  id: number;
  name: string;
  category: string;
  retail_price: number;
  wholesale_price: number;
  bottle_deposit: number;
  reorder_level: number;
};

type Customer = {
  id: number;
  name: string;
  phone: string;
  suki_discount: number;
  suki_status: "standard" | "pending" | "approved";
};

type SaleItemForm = {
  product_id: string;
  quantity: string;
  returned_bottles: string;
  unit_price: string;
};

type SaleForm = {
  sale_type: "retail" | "wholesale";
  location: "store" | "warehouse";
  customer_id: string;
  items: SaleItemForm[];
};

type DashboardStats = {
  today_sales: number;
  month_sales: number;
  stock_units: number;
  active_advances: number;
};

type InventoryItem = {
  location: string;
  product: string;
  quantity: number;
  empty_bottles: number;
  reorder_level: number;
};

type InventoryCountAudit = {
  id: number;
  location: string;
  product: string;
  system_quantity: number;
  physical_quantity: number;
  discrepancy: number;
  recorded_by: string;
};

type StockTransfer = {
  id: number;
  items: Array<{ product: string; quantity: number }>;
  requested_by: string;
  status: string;
  rejection_reason?: string;
  released_by?: string;
  received_by?: string;
};

type Sale = {
  id: number;
  sale_type: string;
  location: string;
  total: number;
  status: string;
};

type SaleReceipt = {
  id: number;
  sale_type: string;
  location: string;
  subtotal: number;
  discount: number;
  bottle_deposit: number;
  total: number;
  issued_at: string;
  customer_name?: string;
  items: Array<{
    product: string;
    quantity: number;
    unit_price: number;
    line_total: number;
    base_unit_price: number;
    discount: number;
    manual_price_override: boolean;
    returned_bottles: number;
    deposit_collected: number;
  }>;
};

type Employee = {
  id: number;
  name: string;
  role: string;
  daily_rate: number;
  wage_balance: number;
};

type AttendanceRecord = {
  id: number;
  employee: string;
  work_date: string;
  time_in: string | null;
  time_out: string | null;
  hours_worked: number | null;
  half_day: boolean;
  net_wage: number;
};

type Advance = {
  employee: string;
  amount: number;
  repaid_amount: number;
  status: string;
  rejection_reason?: string;
  requested_by: string;
  approved_by: string;
  disbursed_by: string;
  disbursement_location: string;
  id: number;
};

type PayrollPayout = {
  id: number;
  employee: string;
  gross_amount: number;
  advance_deduction: number;
  net_amount: number;
  remaining_balance: number;
  location: string;
  employee_acknowledgment: string;
  paid_at: string;
};

type OperationTab =
  | "customers"
  | "suppliers"
  | "supplier-prices"
  | "stock-ledger"
  | "purchases"
  | "returns"
  | "damaged"
  | "deliveries"
  | "shifts"
  | "expenses";

type PurchaseOrderItemRecord = {
  id: number;
  product_id: number;
  product: string;
  ordered_quantity: number;
  receipt_quantity: number;
  received_quantity: number;
  damaged_quantity: number;
  unit_cost: number;
};

type PurchaseOrderRecord = {
  id: number;
  supplier: string;
  receipt_reference: string;
  supplier_receipt_date: string;
  status: string;
  total_cost: number;
  discrepancy: string;
  items: PurchaseOrderItemRecord[];
};

type SupplierProductPriceRecord = {
  supplier_id: number;
  supplier: string;
  product_id: number;
  product: string;
  unit_cost: number;
  updated_by: string;
  updated_at: string;
};

type OperationRecord = { [key: string]: string | number | boolean | null | undefined };

type OperationForm = Record<string, string | boolean>;
type SelectOption = { value: string | number; label: string };
type PurchaseOrderItemForm = {
  product_id: string;
  ordered_quantity: string;
  unit_cost: string;
};
type PurchaseReceiptItemForm = Omit<PurchaseOrderItemRecord, "receipt_quantity" | "damaged_quantity" | "unit_cost"> & {
  receipt_quantity: string;
  counted_quantity: string;
  damaged_quantity: string;
  unit_cost: string;
};

const CASH_DENOMINATIONS = [
  { key: "1000", label: "₱1,000" },
  { key: "500", label: "₱500" },
  { key: "200", label: "₱200" },
  { key: "100", label: "₱100" },
  { key: "50", label: "₱50" },
  { key: "20", label: "₱20" },
  { key: "10", label: "₱10" },
  { key: "5", label: "₱5" },
  { key: "1", label: "₱1" },
  { key: "0.25", label: "₱0.25" },
  { key: "0.10", label: "₱0.10" },
  { key: "0.05", label: "₱0.05" },
  { key: "0.01", label: "₱0.01" },
];

const emptyCashCounts = () => CASH_DENOMINATIONS.reduce<Record<string, string>>((counts, { key }) => {
  counts[key] = "0";
  return counts;
}, {});

type Report = {
  sales_total: number;
  product_revenue: number;
  bottle_deposits: number;
  bottle_refunds: number;
  expenses_total: number;
  purchase_cost: number;
  payroll_cost: number;
  estimated_profit: number | null;
  product_movement: Array<{ product: string; units_sold: number }>;
  fast_moving_items: Array<{ product: string; units_sold: number }>;
  slow_moving_items: Array<{ product: string; units_sold: number }>;
};

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : "Request failed";
}

function api<T>(path: string, options: RequestInit = {}): Promise<T> {
  const token = localStorage.getItem("mixwise_token");
  const headers = new Headers({
    "Content-Type": "application/json",
    ...(token ? { Authorization: `Bearer ${token}` } : {}),
  });
  new Headers(options.headers).forEach((value, key) => headers.set(key, value));
  return fetch(`${API}${path}`, {
    ...options,
    headers,
  }).then(async (response) => {
    const data = await response.json();
    if (!response.ok) throw new Error(data.error || "Request failed");
    return data as T;
  });
}

function Login({ onLogin }: { onLogin: (user: User) => void }) {
  const [username, setUsername] = useState("owner");
  const [password, setPassword] = useState("owner123");
  const [error, setError] = useState("");
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setError("");
    try {
      const result = await api<{ token: string; user: User }>("/api/auth/login", { method: "POST", body: JSON.stringify({ username, password }) });
      localStorage.setItem("mixwise_token", result.token);
      onLogin(result.user);
    } catch (err) {
      setError(errorMessage(err));
    }
  };
  return (
    <main className="login-page">
      <section className="login-card">
        <div className="brand-mark">M</div>
        <p className="eyebrow">Mixwise Marketing</p>
        <h1>Sign in to your workspace</h1>
        <form onSubmit={submit}>
          <label>Username<input value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" /></label>
          <label>Password<input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" /></label>
          {error && <p className="error">{error}</p>}
          <button type="submit">Sign in</button>
        </form>
        <small>Default owner account: owner / owner123</small>
      </section>
    </main>
  );
}

function StatCard({ label, value, tone }: { label: string; value: string; tone: string }) {
  return <article className="stat-card"><span>{label}</span><strong className={tone}>{value}</strong></article>;
}

function Dashboard() {
  const [stats, setStats] = useState<DashboardStats | null>(null);
  useEffect(() => { api<DashboardStats>("/api/dashboard").then(setStats).catch(() => setStats(null)); }, []);
  return (
    <section>
      <div className="page-heading"><div><p className="eyebrow">Overview</p><h1>Good day</h1></div></div>
      <div className="stats-grid">
        <StatCard label="Today's sales" value={stats ? `₱${Number(stats.today_sales).toLocaleString()}` : "—"} tone="green" />
        <StatCard label="Monthly sales" value={stats ? `₱${Number(stats.month_sales).toLocaleString()}` : "—"} tone="blue" />
        <StatCard label="Stock units" value={stats ? Number(stats.stock_units).toLocaleString() : "—"} tone="amber" />
        <StatCard label="Cash advances" value={stats ? `₱${Number(stats.active_advances).toLocaleString()}` : "—"} tone="violet" />
      </div>
      <article className="panel"><h2>Getting started</h2><p>Create products and inventory first, then process sales or warehouse-to-store transfers.</p></article>
    </section>
  );
}

function Products({ user }: { user: User }) {
  const [products, setProducts] = useState<Product[]>([]);
  const [form, setForm] = useState({ name: "", category: "beverage", retail_price: "", wholesale_price: "", bottle_deposit: "", reorder_level: "" });
  const [editingProductId, setEditingProductId] = useState<number | null>(null);
  const [message, setMessage] = useState("");
  const canManageProducts = user.role === "owner";
  const load = () => api<Product[]>("/api/products").then(setProducts).catch(() => setProducts([]));
  useEffect(() => { void load(); }, []);
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    try {
      await api<unknown>("/api/products", { method: editingProductId === null ? "POST" : "PUT", body: JSON.stringify({
        ...(editingProductId === null ? {} : { id: editingProductId }),
        ...form,
        retail_price: Number(form.retail_price),
        wholesale_price: Number(form.wholesale_price),
        bottle_deposit: Number(form.bottle_deposit),
        reorder_level: Number(form.reorder_level),
      }) });
      setMessage(editingProductId === null ? "Product created." : "Product updated.");
      setEditingProductId(null);
      setForm({ name: "", category: "beverage", retail_price: "", wholesale_price: "", bottle_deposit: "", reorder_level: "" });
      load();
    } catch (err) { setMessage(errorMessage(err)); }
  };
  const editProduct = (product: Product) => {
    setEditingProductId(product.id);
    setForm({
      name: product.name,
      category: product.category,
      retail_price: String(product.retail_price),
      wholesale_price: String(product.wholesale_price),
      bottle_deposit: String(product.bottle_deposit),
      reorder_level: String(product.reorder_level),
    });
  };
  const cancelEdit = () => {
    setEditingProductId(null);
    setForm({ name: "", category: "beverage", retail_price: "", wholesale_price: "", bottle_deposit: "", reorder_level: "" });
  };
  return (
    <section>
      <div className="page-heading"><div><p className="eyebrow">Catalog</p><h1>Products</h1></div></div>
      <div className="two-column">
        {canManageProducts && <article className="panel">
          <h2>{editingProductId === null ? "Add product" : "Update product prices"}</h2>
          <form className="grid-form" onSubmit={submit}>
            <label>Product name<input required disabled={editingProductId !== null} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></label>
            <label>Category<select disabled={editingProductId !== null} value={form.category} onChange={(e) => setForm({ ...form, category: e.target.value })}><option value="beverage">Beverage</option><option value="sundry">Sundry</option></select></label>
            <label>Retail price<input required type="number" step="0.01" value={form.retail_price} onChange={(e) => setForm({ ...form, retail_price: e.target.value })} /></label>
            <label>Wholesale price<input required type="number" step="0.01" value={form.wholesale_price} onChange={(e) => setForm({ ...form, wholesale_price: e.target.value })} /></label>
            <label>Bottle deposit<input type="number" step="0.01" value={form.bottle_deposit} onChange={(e) => setForm({ ...form, bottle_deposit: e.target.value })} /></label>
            <label>Reorder level<input type="number" value={form.reorder_level} onChange={(e) => setForm({ ...form, reorder_level: e.target.value })} /></label>
            <button type="submit">{editingProductId === null ? "Save product" : "Save changes"}</button>
            {editingProductId !== null && <button type="button" className="secondary" onClick={cancelEdit}>Cancel edit</button>}
          </form>
          {message && <p className="form-message">{message}</p>}
        </article>}
        <article className="panel"><h2>Product list</h2><DataTable headers={canManageProducts ? ["Name","Retail","Wholesale","Deposit","Reorder","Actions"] : ["Name","Retail","Wholesale","Deposit","Reorder"]} rows={products.map((p) => [
          p.name, `₱${p.retail_price}`, `₱${p.wholesale_price}`, `₱${p.bottle_deposit}`, p.reorder_level,
          ...(canManageProducts ? [<button type="button" onClick={() => editProduct(p)}>Edit prices</button>] : []),
        ])} /></article>
      </div>
    </section>
  );
}

function Inventory({ user }: { user: User }) {
  const [items, setItems] = useState<InventoryItem[]>([]);
  const [products, setProducts] = useState<Product[]>([]);
  const [transfers, setTransfers] = useState<StockTransfer[]>([]);
  const [inventoryCounts, setInventoryCounts] = useState<InventoryCountAudit[]>([]);
  const [form, setForm] = useState({ items: [{ product_id: "", quantity: "1" }] });
  const [countForm, setCountForm] = useState({ location: "warehouse", product_id: "", physical_quantity: "" });
  const [message, setMessage] = useState("");
  const lowStockItems = items.filter((item) => Number(item.quantity) <= Number(item.reorder_level));
  const load = () => {
    api<InventoryItem[]>("/api/inventory").then(setItems).catch(() => setItems([]));
    api<Product[]>("/api/products").then(setProducts).catch(() => setProducts([]));
    api<StockTransfer[]>("/api/transfers").then(setTransfers).catch(() => setTransfers([]));
    if (user.role === "owner") {
      api<InventoryCountAudit[]>("/api/inventory-counts")
        .then(setInventoryCounts)
        .catch((err: unknown) => setMessage(errorMessage(err)));
    }
  };
  useEffect(() => { load(); }, [user.role]);
  const updateTransferItem = (index: number, field: "product_id" | "quantity", value: string) => {
    setForm((current) => ({
      ...current,
      items: current.items.map((item, itemIndex) => itemIndex === index ? { ...item, [field]: value } : item),
    }));
  };
  const requestTransfer = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    try {
      await api<unknown>("/api/transfers", {
        method: "POST",
        body: JSON.stringify({ items: form.items.map((item) => ({ product_id: Number(item.product_id), quantity: Number(item.quantity) })) }),
      });
      setMessage("Transfer request submitted for warehouse review.");
      setForm({ items: [{ product_id: "", quantity: "1" }] });
      load();
    } catch (err) { setMessage(errorMessage(err)); }
  };
  const updateTransfer = async (id: number, action: string, success: string) => {
    try {
      await api<unknown>(`/api/transfers/${id}/${action}`, { method: "POST", body: JSON.stringify({}) });
      setMessage(success);
      load();
    } catch (err) { setMessage(errorMessage(err)); }
  };
  const recordInventoryCount = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    try {
      const result = await api<{ system_quantity: number; physical_quantity: number; discrepancy: number }>("/api/inventory-counts", {
        method: "POST",
        body: JSON.stringify({
          location: countForm.location,
          product_id: Number(countForm.product_id),
          physical_quantity: Number(countForm.physical_quantity),
        }),
      });
      setMessage(`Count recorded. System: ${result.system_quantity}, physical: ${result.physical_quantity}, difference: ${result.discrepancy}.`);
      load();
    } catch (err) { setMessage(errorMessage(err)); }
  };
  const canRequestTransfer = user.role === "owner" || user.role === "store_cashier";
  const canReleaseTransfer = user.role === "owner" || user.role === "warehouse_cashier";
  const canReceiveTransfer = user.role === "owner" || user.role === "store_cashier";
  const transferRows = transfers.map((transfer) => {
    const actions = [];
    if (transfer.status === "requested" && canReleaseTransfer) {
      actions.push(<button key="release" type="button" onClick={() => updateTransfer(transfer.id, "release", "Transfer released from warehouse.")}>Release</button>);
      actions.push(<button key="reject" type="button" onClick={() => updateTransfer(transfer.id, "reject", "Transfer request rejected.")}>Reject</button>);
    }
    if (transfer.status === "released" && canReceiveTransfer) {
      actions.push(<button key="receive" type="button" onClick={() => updateTransfer(transfer.id, "receive", "Transfer received at store.")}>Confirm receipt</button>);
    }
    return [
      transfer.id,
      transfer.items.map((item) => `${item.product} x ${item.quantity}`).join(", "),
      transfer.requested_by,
      transfer.status === "rejected" && transfer.rejection_reason ? `${transfer.status}: ${transfer.rejection_reason}` : transfer.status,
      transfer.released_by || "—",
      transfer.received_by || "—",
      actions.length ? <div className="table-actions">{actions}</div> : "—",
    ];
  });
  return (
    <section>
      <div className="page-heading"><div><p className="eyebrow">Warehouse & store</p><h1>Inventory</h1></div></div>
      {lowStockItems.length > 0 && <div className="low-stock-warning" role="status" aria-live="polite">
        <strong>Low stock warning ({lowStockItems.length})</strong>
        <ul>{lowStockItems.map((item) => <li key={`${item.location}-${item.product}`}>
          {item.product} at {item.location}: {item.quantity} remaining (reorder level: {item.reorder_level})
        </li>)}</ul>
      </div>}
      {user.role === "owner" && <article className="panel">
        <h2>Physical stock audit</h2>
        <form className="grid-form" onSubmit={recordInventoryCount}>
          <label>Location<select value={countForm.location} onChange={(e) => setCountForm({ ...countForm, location: e.target.value })}><option value="warehouse">Warehouse</option><option value="store">Store</option></select></label>
          <label>Product<select required value={countForm.product_id} onChange={(e) => setCountForm({ ...countForm, product_id: e.target.value })}><option value="">Select product</option>{products.map((product) => <option key={product.id} value={product.id}>{product.name}</option>)}</select></label>
          <label>Physical quantity<input required type="number" min="0" step="1" value={countForm.physical_quantity} onChange={(e) => setCountForm({ ...countForm, physical_quantity: e.target.value })} /></label>
          <button type="submit">Record stock count</button>
        </form>
        <h3>Recent stock count audits</h3>
        <DataTable headers={["Location","Product","System quantity","Physical quantity","Difference","Recorded by"]} rows={inventoryCounts.map((count) => [
          count.location, count.product, count.system_quantity, count.physical_quantity, count.discrepancy, count.recorded_by,
        ])} />
      </article>}
      <div className={`two-column ${canRequestTransfer ? "" : "single-column"}`}>
        {canRequestTransfer && <article className="panel"><h2>Request warehouse-to-store transfer</h2><p className="form-hint transfer-help">Add existing catalog products and quantities to one transfer request. This does not create a product or add stock.</p><form className="grid-form" onSubmit={requestTransfer}>
          {form.items.map((item, index) => <div className="stock-transfer-item" key={index}>
            <div className="transfer-item-heading">
              <h3>Item {index + 1}</h3>
              {form.items.length > 1 && <button type="button" className="remove-transfer-item" onClick={() => setForm((current) => ({ ...current, items: current.items.filter((_, itemIndex) => itemIndex !== index) }))}>Remove item</button>}
            </div>
            <label>Product<select required value={item.product_id} onChange={(e) => updateTransferItem(index, "product_id", e.target.value)}><option value="">Select product</option>{products.filter((product) => !form.items.some((selected, selectedIndex) => selectedIndex !== index && Number(selected.product_id) === product.id)).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}</select></label>
            <label>Quantity<input type="number" min="1" required value={item.quantity} onChange={(e) => updateTransferItem(index, "quantity", e.target.value)} /></label>
          </div>)}
          <button type="button" className="add-transfer-item" disabled={form.items.length >= products.length} onClick={() => setForm((current) => ({ ...current, items: [...current.items, { product_id: "", quantity: "1" }] }))}>{form.items.length >= products.length ? `Maximum of ${products.length} ${products.length === 1 ? "item" : "items"} per request` : "Add item to transfer"}</button>
          <button type="submit">Submit request</button>
        </form></article>}
        <article className="panel"><h2>Stock by location</h2><DataTable headers={["Location","Product","Quantity","Empty bottles","Reorder level","Status"]} rows={items.map((i) => [
          i.location,
          i.product,
          i.quantity,
          i.empty_bottles,
          i.reorder_level,
          <span className={`stock-status ${Number(i.quantity) <= Number(i.reorder_level) ? "low" : "available"}`}>
            {Number(i.quantity) <= Number(i.reorder_level) ? "Low stock" : "Available"}
          </span>,
        ])} /></article>
      </div>
      <article className="panel transfer-history">
        <h2>Stock transfer requests</h2>
        <DataTable headers={["Transfer","Items","Requested by","Status","Released by","Received by","Actions"]} rows={transferRows} />
      </article>
      {message && <p className="form-message" role="status">{message}</p>}
    </section>
  );
}

function Sales({ user }: { user: User }) {
  const [sales, setSales] = useState<Sale[]>([]);
  const [products, setProducts] = useState<Product[]>([]);
  const [customers, setCustomers] = useState<Customer[]>([]);
  const [receipt, setReceipt] = useState<SaleReceipt | null>(null);
  const [form, setForm] = useState<SaleForm>({
    sale_type: "retail", location: "store", customer_id: "",
    items: [{ product_id: "", quantity: "1", returned_bottles: "0", unit_price: "" }],
  });
  const [message, setMessage] = useState("");
  const load = () => {
    api<Sale[]>("/api/sales").then(setSales).catch(() => setSales([]));
    api<Product[]>("/api/products").then(setProducts).catch(() => setProducts([]));
    if (user.role === "owner" || user.role === "warehouse_cashier") {
      api<Customer[]>("/api/customers").then(setCustomers).catch(() => setCustomers([]));
    }
  };
  useEffect(() => { load(); }, [user.role]);
  const updateItem = (index: number, field: keyof SaleItemForm, value: string) => {
    setForm((current) => ({
      ...current,
      items: current.items.map((item, itemIndex) => itemIndex === index ? { ...item, [field]: value } : item),
    }));
  };
  const selectedCustomer = customers.find((customer) => customer.id === Number(form.customer_id));
  const canAdjustSukiPrice = form.sale_type === "wholesale" && form.location === "warehouse" &&
    (user.role === "owner" || user.role === "warehouse_cashier") &&
    selectedCustomer?.suki_status === "approved";
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    try {
      const created = await api<Omit<SaleReceipt, "customer_name">>("/api/sales", { method: "POST", body: JSON.stringify({
        sale_type: form.sale_type,
        location: form.location,
        customer_id: form.sale_type === "wholesale" && form.customer_id ? Number(form.customer_id) : undefined,
        paid: true,
        items: form.items.map((item) => ({
          product_id: Number(item.product_id),
          quantity: Number(item.quantity),
          returned_bottles: Number(item.returned_bottles),
          unit_price: canAdjustSukiPrice && item.unit_price.trim() ? Number(item.unit_price) : undefined,
        })),
      }) });
      const customerName = customers.find((customer) => customer.id === Number(form.customer_id))?.name;
      setReceipt({ ...created, customer_name: customerName });
      setForm((current) => ({
        ...current,
        items: current.items.map((item) => ({ ...item, unit_price: "" })),
      }));
      setMessage("Sale completed.");
      load();
    } catch (err) { setMessage(errorMessage(err)); }
  };
  const printReceipt = () => {
    const cleanup = () => document.body.classList.remove("printing-receipt");
    document.body.classList.add("printing-receipt");
    window.addEventListener("afterprint", cleanup, { once: true });
    window.print();
  };
  return (
    <section className="sales-page">
      <div className="page-heading"><div><p className="eyebrow">Transactions</p><h1>Sales</h1></div></div>
      <div className="two-column">
        <article className="panel"><h2>New sale</h2><form className="grid-form" onSubmit={submit}>
          <label>Sale type<select value={form.sale_type} onChange={(e) => setForm({ ...form, sale_type: e.target.value === "wholesale" ? "wholesale" : "retail", items: form.items.map((item) => ({ ...item, unit_price: "" })) })}><option value="retail">Retail</option><option value="wholesale">Wholesale</option></select></label>
          <label>Location<select value={form.location} onChange={(e) => setForm({ ...form, location: e.target.value === "warehouse" ? "warehouse" : "store", items: form.items.map((item) => ({ ...item, unit_price: "" })) })}><option value="store">Store</option><option value="warehouse">Warehouse</option></select></label>
          {form.sale_type === "wholesale" && (user.role === "owner" || user.role === "warehouse_cashier") && <label>Wholesale customer<select value={form.customer_id} onChange={(e) => setForm({ ...form, customer_id: e.target.value, items: form.items.map((item) => ({ ...item, unit_price: "" })) })}><option value="">Standard wholesale pricing</option>{customers.map((customer) => <option key={customer.id} value={customer.id}>{customer.name} ({customer.suki_status === "approved" ? `${customer.suki_discount}% suki` : customer.suki_status === "pending" ? "pending approval; standard pricing" : "standard pricing"})</option>)}</select></label>}
          {form.items.map((item, index) => {
            const product = products.find((candidate) => candidate.id === Number(item.product_id));
            const minimumSukiPrice = product && selectedCustomer
              ? Math.round(product.wholesale_price * (1 - selectedCustomer.suki_discount / 100) * 100) / 100
              : 0;
            return <div className="transfer-item-row" key={index}>
              <label>Product<select required value={item.product_id} onChange={(e) => updateItem(index, "product_id", e.target.value)}><option value="">Select product</option>{products.map((productOption) => <option key={productOption.id} value={productOption.id}>{productOption.name}</option>)}</select></label>
              <label>Quantity<input required type="number" min="1" value={item.quantity} onChange={(e) => updateItem(index, "quantity", e.target.value)} /></label>
              <label>Returned bottles<input type="number" min="0" value={item.returned_bottles} onChange={(e) => updateItem(index, "returned_bottles", e.target.value)} /></label>
              {canAdjustSukiPrice && product && <label>Adjusted unit price (optional)
                <input type="number" min={minimumSukiPrice} max={product.wholesale_price} step="0.01" placeholder={`₱${minimumSukiPrice.toFixed(2)}–₱${product.wholesale_price.toFixed(2)}`} value={item.unit_price} onChange={(e) => updateItem(index, "unit_price", e.target.value)} />
              </label>}
              {form.items.length > 1 && <button type="button" className="remove-transfer-item" onClick={() => setForm((current) => ({ ...current, items: current.items.filter((_, itemIndex) => itemIndex !== index) }))}>Remove</button>}
            </div>;
          })}
          <button type="button" className="add-transfer-item" onClick={() => setForm((current) => ({ ...current, items: [...current.items, { product_id: "", quantity: "1", returned_bottles: "0", unit_price: "" }] }))}>Add another product</button>
          <button type="submit">Complete sale</button>
        </form>{message && <p className="form-message">{message}</p>}</article>
        <article className="panel"><h2>Recent sales</h2><DataTable headers={["Sale ID","Type","Location","Total","Status"]} rows={sales.map((s) => [s.id,s.sale_type,s.location,`₱${Number(s.total).toLocaleString()}`,s.status])} /></article>
      </div>
      {receipt && <article className="panel receipt-print" aria-label="Sale receipt">
        <div className="receipt-heading"><div><p className="eyebrow">Mixwise Marketing</p><h2>Sales receipt</h2></div><strong>#{receipt.id}</strong></div>
        <p className="receipt-meta">Issued {new Date(receipt.issued_at).toLocaleString()} · {receipt.location} · {receipt.sale_type}</p>
        {receipt.customer_name && <p className="receipt-meta">Customer: {receipt.customer_name}</p>}
        <div className="table-wrap"><table><thead><tr><th>Item</th><th>Qty</th><th>Unit price</th><th>Amount</th></tr></thead><tbody>
          {receipt.items.map((item, index) => <React.Fragment key={`${item.product}-${index}`}>
            <tr><td>{item.product}</td><td>{item.quantity}</td><td>₱{item.unit_price.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}</td><td>₱{item.line_total.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}</td></tr>
            {item.discount > 0 && <tr className="receipt-detail"><td colSpan={4}>Standard unit price: ₱{item.base_unit_price.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })} · Suki discount: −₱{item.discount.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}{item.manual_price_override ? " (approved adjusted price)" : ""}</td></tr>}
            {(item.returned_bottles > 0 || item.deposit_collected > 0) && <tr className="receipt-detail"><td colSpan={4}>
              {item.returned_bottles > 0 && `Returned bottles: ${item.returned_bottles}`}
              {item.returned_bottles > 0 && item.deposit_collected > 0 && " · "}
              {item.deposit_collected > 0 && `Bottle deposit: ₱${item.deposit_collected.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`}
            </td></tr>}
          </React.Fragment>)}
        </tbody></table></div>
        <dl className="receipt-totals">
          <div><dt>Subtotal</dt><dd>₱{receipt.subtotal.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}</dd></div>
          {receipt.discount > 0 && <div><dt>Discount</dt><dd>−₱{receipt.discount.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}</dd></div>}
          {receipt.bottle_deposit > 0 && <div><dt>Bottle deposit</dt><dd>₱{receipt.bottle_deposit.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}</dd></div>}
          <div className="receipt-grand-total"><dt>Total</dt><dd>₱{receipt.total.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}</dd></div>
        </dl>
        <p className="receipt-thanks">Thank you for your purchase.</p>
        <div className="no-print"><button type="button" onClick={printReceipt}>Print receipt</button></div>
      </article>}
    </section>
  );
}

function Payroll({ user }: { user: User }) {
  const [employees, setEmployees] = useState<Employee[]>([]);
  const [attendance, setAttendance] = useState<AttendanceRecord[]>([]);
  const [advances, setAdvances] = useState<Advance[]>([]);
  const [payouts, setPayouts] = useState<PayrollPayout[]>([]);
  const [disbursementLocation, setDisbursementLocation] = useState(user.role === "warehouse_cashier" ? "warehouse" : "store");
  const [employeeForm, setEmployeeForm] = useState({ name: "", role: "laborer", daily_rate: "" });
  const [attendanceForm, setAttendanceForm] = useState({ employee_id: "", out: false, half_day: false });
  const [advanceForm, setAdvanceForm] = useState({ employee_id: "", amount: "" });
  const [payoutForm, setPayoutForm] = useState({ employee_id: "", gross_amount: "", location: "store", employee_acknowledgment: "" });
  const [message, setMessage] = useState("");
  const load = () => {
    api<Employee[]>("/api/employees").then(setEmployees).catch(() => setEmployees([]));
    api<AttendanceRecord[]>("/api/attendance").then(setAttendance).catch(() => setAttendance([]));
    api<Advance[]>("/api/advances").then(setAdvances).catch(() => setAdvances([]));
    api<PayrollPayout[]>("/api/payroll").then(setPayouts).catch(() => setPayouts([]));
  };
  useEffect(() => { load(); }, []);
  const submit = async (path: string, body: object, success: string) => {
    try {
      await api<unknown>(path, { method: "POST", body: JSON.stringify(body) });
      setMessage(success);
      if (path === "/api/payroll") {
        setPayoutForm((current) => ({ ...current, employee_id: "", gross_amount: "", employee_acknowledgment: "" }));
      }
      load();
    } catch (err) { setMessage(errorMessage(err)); }
  };
  const canDisburseAdvances = ["owner", "warehouse_cashier", "store_cashier"].includes(user.role);
  const advanceRows = advances.map((advance) => {
    const actions = [];
    if (advance.status === "pending" && user.role === "owner") {
      actions.push(<button key="approve" type="button" onClick={() => submit(`/api/advances/${advance.id}/approve`, {}, "Cash advance approved.")}>Approve</button>);
      actions.push(<button key="reject" type="button" onClick={() => submit(`/api/advances/${advance.id}/reject`, { reason: "" }, "Cash advance rejected.")}>Reject</button>);
    }
    if (advance.status === "approved" && canDisburseAdvances) {
      actions.push(<button key="disburse" type="button" onClick={() => submit(`/api/advances/${advance.id}/disburse`, { location: disbursementLocation }, "Cash advance disbursed.")}>Disburse</button>);
    }
    const status = advance.status === "rejected" && advance.rejection_reason
      ? `${advance.status}: ${advance.rejection_reason}`
      : advance.status;
    return [
      advance.employee,
      `₱${Number(advance.amount).toLocaleString()}`,
      `₱${Math.max(Number(advance.amount) - Number(advance.repaid_amount), 0).toLocaleString()}`,
      status,
      advance.requested_by || "—",
      advance.approved_by || "—",
      advance.disbursed_by ? `${advance.disbursed_by} (${advance.disbursement_location})` : "—",
      actions.length ? <div className="table-actions">{actions}</div> : "—",
    ];
  });
  const attendanceRows = attendance.map((record) => [
    record.employee,
    record.work_date,
    record.time_in ? new Date(record.time_in).toLocaleTimeString() : "—",
    record.time_out ? new Date(record.time_out).toLocaleTimeString() : "—",
    record.hours_worked === null ? "—" : `${record.hours_worked.toFixed(2)} h`,
    record.half_day ? "Yes" : "No",
    `₱${record.net_wage.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`,
  ]);
  return (
    <section>
      <div className="page-heading"><div><p className="eyebrow">Workforce</p><h1>Payroll</h1></div></div>
      <div className={`two-column ${user.role === "owner" ? "" : "single-column"}`}>
        {user.role === "owner" && <article className="panel"><h2>Add employee</h2><form className="grid-form" onSubmit={(e) => { e.preventDefault(); submit("/api/employees", { ...employeeForm, daily_rate: Number(employeeForm.daily_rate) }, "Employee created."); }}>
          <label>Name<input required value={employeeForm.name} onChange={(e) => setEmployeeForm({ ...employeeForm, name: e.target.value })} /></label>
          <label>Role<select value={employeeForm.role} onChange={(e) => setEmployeeForm({ ...employeeForm, role: e.target.value })}><option value="laborer">Laborer</option><option value="driver">Truck driver</option><option value="saleslady">Saleslady</option><option value="cashier">Cashier</option></select></label>
          <label>Daily wage<input type="number" step="0.01" value={employeeForm.daily_rate} onChange={(e) => setEmployeeForm({ ...employeeForm, daily_rate: e.target.value })} /></label>
          <button type="submit">Save employee</button>
        </form></article>}
        <article className="panel"><h2>Employees</h2><DataTable headers={["Name","Role","Daily wage","Balance"]} rows={employees.map((e) => [e.name,e.role,`₱${e.daily_rate}`,`₱${e.wage_balance}`])} /></article>
      </div>
      <div className="two-column" style={{ marginTop: "16px" }}>
        <article className="panel"><h2>Attendance</h2><form className="grid-form" onSubmit={(e) => { e.preventDefault(); submit("/api/attendance", { employee_id: Number(attendanceForm.employee_id), out: attendanceForm.out, half_day: attendanceForm.half_day }, "Attendance recorded."); }}>
          <label>Employee<select required value={attendanceForm.employee_id} onChange={(e) => setAttendanceForm({ ...attendanceForm, employee_id: e.target.value })}><option value="">Select employee</option>{employees.map((e) => <option key={e.id} value={e.id}>{e.name}</option>)}</select></label>
          <label>Record<select value={attendanceForm.out ? "out" : "in"} onChange={(e) => setAttendanceForm({ ...attendanceForm, out: e.target.value === "out", half_day: false })}><option value="in">Time in</option><option value="out">Time out</option></select></label>
          {attendanceForm.out && <label><input type="checkbox" checked={attendanceForm.half_day} onChange={(e) => setAttendanceForm({ ...attendanceForm, half_day: e.target.checked })} /> Half day</label>}
          <button type="submit">Save attendance</button>
        </form></article>
        <article className="panel"><h2>Request cash advance</h2><form className="grid-form" onSubmit={(e) => { e.preventDefault(); submit("/api/advances", { employee_id: Number(advanceForm.employee_id), amount: Number(advanceForm.amount) }, "Cash advance request submitted for approval."); }}>
          <label>Employee<select required value={advanceForm.employee_id} onChange={(e) => setAdvanceForm({ ...advanceForm, employee_id: e.target.value })}><option value="">Select employee</option>{employees.map((e) => <option key={e.id} value={e.id}>{e.name}</option>)}</select></label>
          <label>Amount<input required type="number" min="0.01" step="0.01" value={advanceForm.amount} onChange={(e) => setAdvanceForm({ ...advanceForm, amount: e.target.value })} /></label>
          <button type="submit">Submit request</button>
        </form></article>
      </div>
      <article className="panel transfer-history"><h2>Recent attendance</h2>
        <DataTable headers={["Employee","Date","Time in","Time out","Hours","Half-day","Net wage"]} rows={attendanceRows} />
      </article>
      <article className="panel transfer-history"><h2>Cash advance history</h2>
        {user.role === "owner" && <label>Cash drawer for advance disbursement<select value={disbursementLocation} onChange={(e) => setDisbursementLocation(e.target.value)}><option value="warehouse">Warehouse</option><option value="store">Store</option></select></label>}
        <DataTable headers={["Employee","Amount","Outstanding","Status","Requested by","Approved by","Disbursed by / location","Actions"]} rows={advanceRows} />
      </article>
      <div className={`two-column ${user.role === "owner" ? "" : "single-column"}`} style={{ marginTop: "16px" }}>
        {user.role === "owner" && <article className="panel"><h2>Disburse salary</h2><form className="grid-form" onSubmit={(e) => { e.preventDefault(); submit("/api/payroll", { employee_id: Number(payoutForm.employee_id), gross_amount: Number(payoutForm.gross_amount), location: payoutForm.location, employee_acknowledgment: payoutForm.employee_acknowledgment }, "Salary payout disbursed."); }}>
          <label>Employee<select required value={payoutForm.employee_id} onChange={(e) => setPayoutForm({ ...payoutForm, employee_id: e.target.value })}><option value="">Select employee</option>{employees.map((e) => <option key={e.id} value={e.id}>{e.name}</option>)}</select></label>
          <label>Gross wages to settle<input required type="number" min="0.01" step="0.01" value={payoutForm.gross_amount} onChange={(e) => setPayoutForm({ ...payoutForm, gross_amount: e.target.value })} /></label>
          <label>Cash drawer<select required value={payoutForm.location} onChange={(e) => setPayoutForm({ ...payoutForm, location: e.target.value })}><option value="warehouse">Warehouse</option><option value="store">Store</option></select></label>
          <label>Employee initials / acknowledgment<input required maxLength={100} value={payoutForm.employee_acknowledgment} onChange={(e) => setPayoutForm({ ...payoutForm, employee_acknowledgment: e.target.value })} /></label>
          <p className="form-hint">Have the employee enter their initials at payout; this acknowledgment is saved with the payroll record.</p>
          <button type="submit">Disburse payout</button>
        </form></article>}
        <article className="panel"><h2>Recent payouts</h2><DataTable headers={["Employee","Gross","Deductions","Net","Location","Initials / acknowledgment","Paid at"]} rows={payouts.map((p) => [p.employee,`₱${p.gross_amount}`,`₱${p.advance_deduction}`,`₱${p.net_amount}`,p.location || "—",p.employee_acknowledgment || "—",new Date(p.paid_at).toLocaleString()])} /></article>
      </div>
      {message && <p className="form-message" style={{ margin: "16px 0" }}>{message}</p>}
    </section>
  );
}

function Operations({ user }: { user: User }) {
  const [tab, setTab] = useState<OperationTab>("customers");
  const [data, setData] = useState<OperationRecord[]>([]);
  const [cashAudits, setCashAudits] = useState<OperationRecord[]>([]);
  const [purchaseOrders, setPurchaseOrders] = useState<PurchaseOrderRecord[]>([]);
  const [products, setProducts] = useState<Product[]>([]);
  const [suppliers, setSuppliers] = useState<Array<{ id: number; name: string }>>([]);
  const [supplierPrices, setSupplierPrices] = useState<SupplierProductPriceRecord[]>([]);
  const [form, setForm] = useState<OperationForm>({});
  const [purchaseItems, setPurchaseItems] = useState<PurchaseOrderItemForm[]>([{
    product_id: "", ordered_quantity: "", unit_cost: "",
  }]);
  const [receivingPurchaseId, setReceivingPurchaseId] = useState<number | null>(null);
  const [receivingItems, setReceivingItems] = useState<PurchaseReceiptItemForm[]>([]);
  const [auditingShiftId, setAuditingShiftId] = useState<number | null>(null);
  const [ownerAuditCounts, setOwnerAuditCounts] = useState<Record<string, string>>(emptyCashCounts);
  const [activeAuditLocation, setActiveAuditLocation] = useState("store");
  const [activeAuditCounts, setActiveAuditCounts] = useState<Record<string, string>>(emptyCashCounts);
  const [selectedShiftReport, setSelectedShiftReport] = useState<OperationRecord | null>(null);
  const [editingCustomerId, setEditingCustomerId] = useState<number | null>(null);
  const [editingSupplierId, setEditingSupplierId] = useState<number | null>(null);
  const [message, setMessage] = useState("");
  const endpoints: Record<OperationTab, string> = { customers: "/api/customers", suppliers: "/api/suppliers", "supplier-prices": "/api/supplier-prices", "stock-ledger": "/api/stock-transactions", purchases: "/api/purchases", returns: "/api/bottle-returns", damaged: "/api/damaged-stock", deliveries: "/api/deliveries", shifts: "/api/shifts", expenses: "/api/expenses" };
  const load = () => {
    if (tab === "purchases") {
      api<PurchaseOrderRecord[]>(endpoints[tab]).then(setPurchaseOrders).catch(() => setPurchaseOrders([]));
      setData([]);
    } else {
      api<OperationRecord[]>(endpoints[tab]).then(setData).catch(() => setData([]));
      setPurchaseOrders([]);
    }
    if (tab === "shifts" && user.role === "owner") {
      api<OperationRecord[]>("/api/cash-audits").then(setCashAudits).catch(() => setCashAudits([]));
    } else {
      setCashAudits([]);
    }
    api<Product[]>("/api/products").then(setProducts).catch(() => setProducts([]));
    api<Array<{ id: number; name: string }>>("/api/suppliers").then(setSuppliers).catch(() => setSuppliers([]));
    if (user.role === "owner" || user.role === "warehouse_cashier") {
      api<SupplierProductPriceRecord[]>("/api/supplier-prices").then(setSupplierPrices).catch(() => setSupplierPrices([]));
    } else {
      setSupplierPrices([]);
    }
  };
  useEffect(load, [tab]);
  const updatePurchaseItem = (index: number, field: keyof PurchaseOrderItemForm, value: string) => {
    setPurchaseItems((current) => current.map((item, itemIndex) => {
      if (itemIndex !== index) return item;
      const updated = { ...item, [field]: value };
      if (field === "product_id") {
        const capitalPrice = supplierPrices.find((price) =>
          price.supplier_id === Number(form.supplier_id) && price.product_id === Number(value));
        if (capitalPrice) updated.unit_cost = String(capitalPrice.unit_cost);
      }
      return updated;
    }));
  };
  const updateReceivingItem = (index: number, field: "receipt_quantity" | "counted_quantity" | "damaged_quantity" | "unit_cost", value: string) => {
    setReceivingItems((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, [field]: value } : item));
    if (field === "receipt_quantity" || field === "counted_quantity") {
      setForm((current) => ({ ...current, discrepancy_confirmed: false }));
    }
  };
  const progressDelivery = async (id: number, status: "dispatched" | "completed") => {
    try {
      await api<unknown>("/api/deliveries", { method: "PUT", body: JSON.stringify({ id, status }) });
      setMessage(status === "dispatched" ? "Delivery dispatched." : "Driver confirmation recorded; delivery completed.");
      load();
    } catch (err) { setMessage(errorMessage(err)); }
  };
  const approvePurchaseOrder = async (id: number) => {
    try {
      await api<unknown>("/api/purchase-order-approvals", {
        method: "POST",
        body: JSON.stringify({ id }),
      });
      setMessage("Purchase order approved for restocking.");
      load();
    } catch (err) { setMessage(errorMessage(err)); }
  };
  const submitOwnerCashAudit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (auditingShiftId === null) return;
    try {
      const result = await api<{ expected_cash: number; actual_cash: number; cash_discrepancy: number }>("/api/shifts/audit", {
        method: "POST",
        body: JSON.stringify({
          shift_id: auditingShiftId,
          cash_counts: Object.fromEntries(CASH_DENOMINATIONS.map(({ key }) => [key, Number(ownerAuditCounts[key] || 0)])),
        }),
      });
      setMessage(`Owner audit saved. Expected: ₱${result.expected_cash}, recounted: ₱${result.actual_cash}, difference: ₱${result.cash_discrepancy}.`);
      setAuditingShiftId(null);
      setOwnerAuditCounts(emptyCashCounts());
      load();
    } catch (err) { setMessage(errorMessage(err)); }
  };
  const submitActiveCashAudit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    try {
      const result = await api<{ expected_cash: number; actual_cash: number; cash_discrepancy: number }>("/api/cash-audits", {
        method: "POST",
        body: JSON.stringify({
          location: activeAuditLocation,
          cash_counts: Object.fromEntries(CASH_DENOMINATIONS.map(({ key }) => [key, Number(activeAuditCounts[key] || 0)])),
        }),
      });
      setMessage(`Active drawer audit saved. Expected: ₱${result.expected_cash}, counted: ₱${result.actual_cash}, difference: ₱${result.cash_discrepancy}.`);
      setActiveAuditCounts(emptyCashCounts());
      load();
    } catch (err) { setMessage(errorMessage(err)); }
  };
  const startOwnerCashAudit = (id: number) => {
    setAuditingShiftId(id);
    setOwnerAuditCounts(emptyCashCounts());
  };
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    let body: object = form;
    let method = "POST";
    if (tab === "customers" && editingCustomerId !== null) {
      body = {
        id: editingCustomerId,
        suki_discount: Number(form.suki_discount),
        suki_status: form.suki_status,
      };
      method = "PUT";
    } else if (tab === "customers") {
      body = {
        name: form.name,
        phone: form.phone,
        suki_discount: Number(form.suki_discount || 0),
      };
    }
    if (tab === "supplier-prices") body = {
      supplier_id: Number(form.supplier_id),
      product_id: Number(form.product_id),
      unit_cost: Number(form.unit_cost),
    };
    if (tab === "purchases" && receivingPurchaseId === null) body = {
      supplier_id: Number(form.supplier_id),
      items: purchaseItems.map((item) => ({
        product_id: Number(item.product_id),
        ordered_quantity: Number(item.ordered_quantity),
        unit_cost: Number(item.unit_cost),
      })),
    };
    if (tab === "purchases" && receivingPurchaseId !== null) {
      method = "PUT";
      body = {
        id: receivingPurchaseId,
        receipt_reference: form.receipt_reference,
        receipt_date: form.receipt_date,
        discrepancy_confirmed: form.discrepancy_confirmed === true,
        items: receivingItems.map((item) => ({
          purchase_order_item_id: item.id,
          receipt_quantity: Number(item.receipt_quantity),
          counted_quantity: Number(item.counted_quantity),
          damaged_quantity: Number(item.damaged_quantity),
          unit_cost: Number(item.unit_cost),
        })),
      };
    }
    if (tab === "suppliers" && editingSupplierId !== null) {
      body = { id: editingSupplierId, name: form.name, contact: form.contact };
      method = "PUT";
    }
    if (tab === "damaged") body = { location: form.location || "warehouse", product_id: Number(form.product_id), quantity: Number(form.quantity), reason: form.reason, unit_cost: Number(form.unit_cost) };
    if (tab === "returns") body = { product_id: Number(form.product_id), quantity: Number(form.quantity), receipt_reference: form.receipt_reference };
    if (tab === "deliveries") body = { sale_id: Number(form.sale_id), customer_name: form.customer_name, destination: form.destination, driver_name: form.driver_name };
    if (tab === "shifts") body = {
      location: form.location || "store",
      cash_counts: Object.fromEntries(CASH_DENOMINATIONS.map(({ key }) => [key, Number(form[`cash_${key}`] || 0)])),
      inventory_mismatch: Number(form.inventory_mismatch || 0),
    };
    if (tab === "expenses") body = { location: form.location || "store", purpose: form.purpose, amount: Number(form.amount) };
    try {
      await api<unknown>(endpoints[tab], { method, body: JSON.stringify(body) });
      setMessage(
        tab === "supplier-prices" ? "Supplier capital price saved."
          : tab === "customers" && editingCustomerId !== null ? "Suki pricing updated."
          : tab === "customers" ? user.role === "owner" ? "Customer saved." : "Customer saved; requested Suki pricing is pending owner approval."
            : tab === "suppliers" && editingSupplierId !== null ? "Supplier updated."
              : tab === "purchases" ? receivingPurchaseId === null ? "Purchase order submitted for owner approval." : "Supplier stock-in recorded."
                : "Record saved.",
      );
      setForm({});
      if (tab === "purchases") {
        setPurchaseItems([{ product_id: "", ordered_quantity: "", unit_cost: "" }]);
        setReceivingPurchaseId(null);
        setReceivingItems([]);
      }
      setEditingCustomerId(null);
      setEditingSupplierId(null);
      load();
    } catch (err) { setMessage(errorMessage(err)); }
  };
  const exportShiftReport = (shift: OperationRecord) => {
    const reportRows = [
      ["Shift report", "Mixwise Marketing"],
      ["Shift ID", shift.id],
      ["Location", shift.location],
      ["Cashier", shift.cashier],
      ["Closed at", shift.closed_at],
      ["Status", shift.status],
      ["Expected cash", Number(shift.expected_cash || 0).toFixed(2)],
      ["Cashier counted", Number(shift.actual_cash || 0).toFixed(2)],
      ["Cash discrepancy", Number(shift.cash_discrepancy || 0).toFixed(2)],
      ["Inventory discrepancy", Number(shift.inventory_discrepancy || 0).toFixed(2)],
      ["Cashier denomination counts", JSON.stringify(shift.cash_counts ?? {})],
      ["Owner actual cash", Number(shift.owner_actual_cash || 0).toFixed(2)],
      ["Owner cash discrepancy", Number(shift.owner_cash_discrepancy || 0).toFixed(2)],
      ["Owner denomination counts", JSON.stringify(shift.owner_cash_counts ?? {})],
      ["Audited by", shift.owner_audited_by || "—"],
      ["Audited at", shift.owner_audited_at || "—"],
    ];
    const csv = reportRows.map((row) => row.map((value) => `"${String(value ?? "").replace(/"/g, '""')}"`).join(",")).join("\r\n");
    const blob = new Blob(["\uFEFF", csv], { type: "text/csv;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `mixwise-shift-${shift.id}-report.csv`;
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 0);
  };
  const printShiftReport = () => {
    const cleanup = () => document.body.classList.remove("printing-shift-report");
    document.body.classList.add("printing-shift-report");
    window.addEventListener("afterprint", cleanup, { once: true });
    window.print();
  };
  const tabs: Array<[OperationTab, string]> = [["customers","Customers"],["suppliers","Suppliers"],["supplier-prices","Supplier prices"],["stock-ledger","Stock ledger"],["purchases","Purchasing"],["returns","Bottle refunds"],["damaged","Damaged"],["deliveries","Deliveries"],["shifts","Shift close & reports"],["expenses","Petty cash"]];
  const visibleTabs = tabs.filter(([id]) =>
    (id !== "purchases" && id !== "supplier-prices" && id !== "stock-ledger")
    || user.role === "owner"
    || (id === "purchases" && user.role === "warehouse_cashier"));
  const editCustomerSuki = (customer: OperationRecord) => {
    if (typeof customer.id !== "number") return;
    setEditingCustomerId(customer.id);
    setEditingSupplierId(null);
    setForm({ suki_discount: String(customer.suki_discount ?? 0), suki_status: "" });
  };
  const editSupplier = (supplier: OperationRecord) => {
    if (typeof supplier.id !== "number") return;
    setEditingCustomerId(null);
    setEditingSupplierId(supplier.id);
    setForm({ name: String(supplier.name ?? ""), contact: String(supplier.contact ?? "") });
  };
  const editSupplierPrice = (price: OperationRecord) => {
    if (typeof price.supplier_id !== "number" || typeof price.product_id !== "number") return;
    setForm({
      supplier_id: String(price.supplier_id),
      product_id: String(price.product_id),
      unit_cost: String(price.unit_cost),
    });
  };
  const receivePurchaseOrder = (order: PurchaseOrderRecord) => {
    const today = new Date();
    const receiptDate = `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, "0")}-${String(today.getDate()).padStart(2, "0")}`;
    setReceivingPurchaseId(order.id);
    setReceivingItems(order.items.map((item) => ({
      ...item,
      receipt_quantity: String(item.ordered_quantity),
      counted_quantity: String(item.ordered_quantity),
      damaged_quantity: "0",
      unit_cost: String(item.unit_cost),
    })));
    setForm({ receipt_reference: "", receipt_date: receiptDate, discrepancy_confirmed: false });
  };
  const purchaseCountsDiffer = receivingItems.some((item) =>
    (item.receipt_quantity !== "" && Number(item.receipt_quantity) !== Number(item.ordered_quantity))
    || (item.receipt_quantity !== "" && item.counted_quantity !== ""
      && Number(item.receipt_quantity) !== Number(item.counted_quantity)));
  const headers: Record<OperationTab, string[]> = {
    customers: ["Name","Phone","Suki discount","Status", ...(user.role === "owner" ? ["Actions"] : [])], suppliers: user.role === "owner" ? ["Name","Contact","Actions"] : ["Name","Contact"], "supplier-prices": ["Supplier","Product","Capital price","Updated by","Updated at","Actions"], "stock-ledger": ["Location","Product","Movement","Quantity change","Reference","Unit cost","Recorded by","Time"], purchases: ["Supplier","Ordered items","Receipt","Receipt date","Status","Cost","Discrepancy","Actions"],
    returns: ["Location","Product","Quantity","Refund","Receipt ID"],
    damaged: ["Location","Product","Quantity","Cost"],
    deliveries: ["Sale","Customer","Destination","Driver","Status","Dispatched","Confirmed", ...(user.role === "owner" || user.role === "warehouse_cashier" ? ["Actions"] : [])],
    shifts: ["Location","Expected","Cashier actual","Cashier counts", ...(user.role === "owner" ? ["Owner recount","Owner difference","Owner counts","Audited by","Audited at"] : []), "Status","Discrepancy","Shift report", ...(user.role === "owner" ? ["Actions"] : [])], expenses: ["Location","Purpose","Amount"]
  };
  const purchaseRows = purchaseOrders.map((order) => {
    const canApprove = user.role === "owner" && order.status === "awaiting_approval";
    const canReceive = (user.role === "owner" || user.role === "warehouse_cashier") && order.status === "approved";
    return [
      order.supplier,
      order.items.map((item) => `${item.product} x ${item.ordered_quantity}`).join(", "),
      order.receipt_reference || "—",
      order.supplier_receipt_date || "—",
      order.status,
      order.status === "completed" ? `₱${order.total_cost}` : "—",
      order.discrepancy || "—",
      canApprove
        ? <button type="button" onClick={() => approvePurchaseOrder(order.id)}>Approve restocking</button>
        : canReceive ? <button type="button" onClick={() => receivePurchaseOrder(order)}>Record stock-in</button> : "—",
    ];
  });
  const rows = tab === "purchases" ? purchaseRows : data.map((d) => {
    if (tab === "customers") return [
      d.name, d.phone, `${d.suki_discount}%`,
      d.suki_status === "approved" ? "Approved" : d.suki_status === "pending" ? "Pending owner approval" : "Standard",
      ...(user.role === "owner" ? [<button type="button" onClick={() => editCustomerSuki(d)}>Review Suki tier</button>] : []),
    ];
    if (tab === "suppliers") return [
      d.name,
      d.contact,
      ...(user.role === "owner" && typeof d.id === "number"
        ? [<button type="button" onClick={() => editSupplier(d)}>Edit supplier</button>]
        : []),
    ];
    if (tab === "supplier-prices") return [
      d.supplier, d.product, `₱${d.unit_cost}`, d.updated_by,
      d.updated_at ? new Date(String(d.updated_at)).toLocaleString() : "—",
      <button type="button" onClick={() => editSupplierPrice(d)}>Edit price</button>,
    ];
    if (tab === "stock-ledger") return [
      d.location, d.product, d.transaction_type, d.quantity, d.reference,
      d.has_unit_cost ? `₱${d.unit_cost}` : "—", d.recorded_by,
      d.created_at ? new Date(String(d.created_at)).toLocaleString() : "—",
    ];
    if (tab === "returns") return [d.location,d.product,d.quantity,`₱${d.refund_amount}`,d.receipt_reference];
    if (tab === "damaged") return [d.location,d.product,d.quantity,`₱${d.absorbed_cost}`];
    if (tab === "deliveries") {
      const deliveryId = typeof d.id === "number" ? d.id : null;
      const canProgress = user.role === "owner" || user.role === "warehouse_cashier";
      const action = !canProgress || deliveryId === null ? "—"
        : d.status === "pending"
          ? <button type="button" onClick={() => progressDelivery(deliveryId, "dispatched")}>Dispatch</button>
          : d.status === "dispatched"
            ? <button type="button" onClick={() => progressDelivery(deliveryId, "completed")}>Record driver confirmation</button>
            : "—";
      return [
        d.sale_id || "—", d.customer_name, d.destination, d.driver_name, d.status,
        d.dispatched_at ? new Date(String(d.dispatched_at)).toLocaleString() : "—",
        d.confirmed_at ? new Date(String(d.confirmed_at)).toLocaleString() : "—",
        ...(canProgress ? [action] : []),
      ];
    }
    if (tab === "shifts") {
      const audited = Boolean(d.owner_audited_at);
      const shiftId = typeof d.id === "number" ? d.id : null;
      const auditAction = user.role !== "owner" || shiftId === null || d.status !== "closed"
        ? "—"
        : <button type="button" onClick={() => startOwnerCashAudit(shiftId)}>{audited ? "Recount cash" : "Owner audit"}</button>;
      const reportAction = shiftId === null ? "—" : <div className="table-actions">
        <button type="button" onClick={() => setSelectedShiftReport(d)}>View</button>
        <button type="button" className="secondary" onClick={() => exportShiftReport(d)}>CSV</button>
      </div>;
      return [
        d.location, `₱${d.expected_cash}`, `₱${d.actual_cash}`, JSON.stringify(d.cash_counts),
        ...(user.role === "owner" ? [
          audited ? `₱${d.owner_actual_cash}` : "—",
          audited ? `₱${d.owner_cash_discrepancy}` : "—",
          audited ? JSON.stringify(d.owner_cash_counts) : "—",
          audited ? d.owner_audited_by : "—",
          audited ? new Date(String(d.owner_audited_at)).toLocaleString() : "—",
        ] : []),
        d.status, `₱${d.cash_discrepancy}`,
        reportAction,
        ...(user.role === "owner" ? [auditAction] : []),
      ];
    }
    return [d.location,d.purpose,`₱${d.amount}`];
  });
  const input = (name: string, label: string, type = "text", options: SelectOption[] | null = null) => (
    <label>{label}{options ? <select value={String(form[name] ?? "")} onChange={(e) => setForm({ ...form, [name]: e.target.value })}><option value="">Select</option>{options.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}</select> : <input type={type} value={String(form[name] ?? "")} onChange={(e) => setForm({ ...form, [name]: e.target.value })} />}</label>
  );
  return (
    <section className="operations-page">
      <div className="page-heading"><div><p className="eyebrow">Operations</p><h1>{tabs.find((t) => t[0] === tab)?.[1]}</h1></div></div>
      <div className="operation-tabs">{visibleTabs.map(([id,label]) => <button key={id} className={tab === id ? "active" : ""} onClick={() => { setTab(id); setForm({}); setPurchaseItems([{ product_id: "", ordered_quantity: "", unit_cost: "" }]); setReceivingPurchaseId(null); setReceivingItems([]); setAuditingShiftId(null); setOwnerAuditCounts(emptyCashCounts()); setEditingCustomerId(null); setEditingSupplierId(null); setMessage(""); }}>{label}</button>)}</div>
      {tab === "shifts" && selectedShiftReport && <article className="panel shift-report-print" style={{ marginTop: "16px" }}>
        <div className="page-heading"><div><p className="eyebrow">Shift #{selectedShiftReport.id}</p><h2>Shift reconciliation report</h2></div><div className="no-print report-actions">
          <button type="button" onClick={printShiftReport}>Print report</button>
          <button type="button" className="secondary" onClick={() => exportShiftReport(selectedShiftReport)}>Export CSV</button>
          <button type="button" className="secondary" onClick={() => setSelectedShiftReport(null)}>Close</button>
        </div></div>
        <dl className="shift-report-details">
          <div><dt>Location</dt><dd>{selectedShiftReport.location}</dd></div>
          <div><dt>Cashier</dt><dd>{selectedShiftReport.cashier || "—"}</dd></div>
          <div><dt>Closed at</dt><dd>{selectedShiftReport.closed_at ? new Date(String(selectedShiftReport.closed_at)).toLocaleString() : "—"}</dd></div>
          <div><dt>Status</dt><dd>{selectedShiftReport.status}</dd></div>
          <div><dt>Expected cash</dt><dd>₱{Number(selectedShiftReport.expected_cash || 0).toFixed(2)}</dd></div>
          <div><dt>Cashier counted</dt><dd>₱{Number(selectedShiftReport.actual_cash || 0).toFixed(2)}</dd></div>
          <div><dt>Cash difference</dt><dd>₱{Number(selectedShiftReport.cash_discrepancy || 0).toFixed(2)}</dd></div>
          <div><dt>Inventory difference</dt><dd>{Number(selectedShiftReport.inventory_discrepancy || 0)}</dd></div>
          <div><dt>Owner recount</dt><dd>{selectedShiftReport.owner_audited_at ? `₱${Number(selectedShiftReport.owner_actual_cash || 0).toFixed(2)}` : "Not audited"}</dd></div>
          <div><dt>Owner cash difference</dt><dd>{selectedShiftReport.owner_audited_at ? `₱${Number(selectedShiftReport.owner_cash_discrepancy || 0).toFixed(2)}` : "—"}</dd></div>
          <div><dt>Audited by / at</dt><dd>{selectedShiftReport.owner_audited_at ? `${selectedShiftReport.owner_audited_by} · ${new Date(String(selectedShiftReport.owner_audited_at)).toLocaleString()}` : "—"}</dd></div>
        </dl>
        <div className="two-column">
          <div><h3>Cashier denomination count</h3><pre>{JSON.stringify(selectedShiftReport.cash_counts ?? {}, null, 2)}</pre></div>
          <div><h3>Owner denomination recount</h3><pre>{JSON.stringify(selectedShiftReport.owner_cash_counts ?? {}, null, 2)}</pre></div>
        </div>
      </article>}
      {tab === "shifts" && user.role === "owner" && <div className="two-column" style={{ marginTop: "16px" }}>
        <article className="panel"><h2>Unannounced cash drawer count</h2>
          <p>Records an independent count without closing a shift. Expected cash is calculated from today’s recorded sales, expenses, refunds, advances, and payroll; opening float is not included.</p>
          <form className="grid-form" onSubmit={submitActiveCashAudit}>
            <label>Cash drawer<select required value={activeAuditLocation} onChange={(e) => setActiveAuditLocation(e.target.value)}><option value="store">Store</option><option value="warehouse">Warehouse</option></select></label>
            {CASH_DENOMINATIONS.map(({ key, label }) => <label key={key}>{label} count<input required type="number" min="0" step="1" value={activeAuditCounts[key]} onChange={(e) => setActiveAuditCounts({ ...activeAuditCounts, [key]: e.target.value })} /></label>)}
            <button type="submit">Save independent count</button>
          </form>
        </article>
        <article className="panel"><h2>Recent independent cash audits</h2>
          <DataTable headers={["Location","Expected","Counted","Difference","Denomination counts","Audited by","Audited at"]} rows={cashAudits.map((audit) => [
            audit.location, `₱${audit.expected_cash}`, `₱${audit.actual_cash}`, `₱${audit.cash_discrepancy}`,
            JSON.stringify(audit.cash_counts), audit.audited_by || "—",
            audit.audited_at ? new Date(String(audit.audited_at)).toLocaleString() : "—",
          ])} />
        </article>
      </div>}
      {tab === "shifts" && user.role === "owner" && auditingShiftId !== null && <article className="panel" style={{ marginTop: "16px" }}>
        <h2>Owner cash audit · Shift #{auditingShiftId}</h2>
        <p>Count the handed-over cash independently from the cashier’s close count.</p>
        <form className="grid-form" onSubmit={submitOwnerCashAudit}>
          {CASH_DENOMINATIONS.map(({ key, label }) => <label key={key}>{label} owner count<input required type="number" min="0" step="1" value={ownerAuditCounts[key]} onChange={(e) => setOwnerAuditCounts({ ...ownerAuditCounts, [key]: e.target.value })} /></label>)}
          <button type="submit">Save owner audit</button>
          <button type="button" className="secondary" onClick={() => setAuditingShiftId(null)}>Cancel audit</button>
        </form>
      </article>}
      <div className={`two-column ${tab === "stock-ledger" ? "single-column" : ""}`} style={{ marginTop: "16px" }}>
        {tab !== "stock-ledger" && <article className="panel"><h2>{tab === "customers" && editingCustomerId !== null ? "Review Suki tier" : tab === "purchases" ? receivingPurchaseId === null ? "Create purchase order" : `Receive purchase order #${receivingPurchaseId}` : "New record"}</h2><form className="grid-form" onSubmit={submit}>
          {tab === "customers" && editingCustomerId === null && <>{input("name","Customer name")}{input("phone","Phone")}<label>Requested Suki discount %<input type="number" min="0" max="100" step="0.01" value={String(form.suki_discount ?? "")} onChange={(e) => setForm({ ...form, suki_discount: e.target.value })} /></label><p className="form-hint">{user.role === "owner" ? "Owner-created Suki discounts are approved immediately." : "Requested discounts use standard wholesale pricing until approved by the owner."}</p></>}
          {tab === "customers" && editingCustomerId !== null && <><label>Suki discount %<input required type="number" min="0" max="100" step="0.01" value={String(form.suki_discount ?? "")} onChange={(e) => setForm({ ...form, suki_discount: e.target.value })} /></label><label>Owner decision<select required value={String(form.suki_status ?? "")} onChange={(e) => setForm({ ...form, suki_status: e.target.value })}><option value="">Select decision</option><option value="approved">Approve discount</option><option value="standard">Use standard pricing</option></select></label><button type="button" className="secondary" onClick={() => { setEditingCustomerId(null); setForm({}); }}>Cancel review</button></>}
          {tab === "suppliers" && <>{input("name","Supplier name")}{input("contact","Contact")}{editingSupplierId !== null && <button type="button" className="secondary" onClick={() => { setEditingSupplierId(null); setForm({}); }}>Cancel edit</button>}</>}
          {tab === "supplier-prices" && <>
            <label>Supplier<select required value={String(form.supplier_id ?? "")} onChange={(e) => {
              const supplierId = e.target.value;
              const existing = supplierPrices.find((price) =>
                price.supplier_id === Number(supplierId) && price.product_id === Number(form.product_id));
              setForm({ ...form, supplier_id: supplierId, unit_cost: existing ? String(existing.unit_cost) : "" });
            }}><option value="">Select supplier</option>{suppliers.map((supplier) => <option key={supplier.id} value={supplier.id}>{supplier.name}</option>)}</select></label>
            <label>Product<select required value={String(form.product_id ?? "")} onChange={(e) => {
              const productId = e.target.value;
              const existing = supplierPrices.find((price) =>
                price.supplier_id === Number(form.supplier_id) && price.product_id === Number(productId));
              setForm({ ...form, product_id: productId, unit_cost: existing ? String(existing.unit_cost) : "" });
            }}><option value="">Select product</option>{products.map((product) => <option key={product.id} value={product.id}>{product.name}</option>)}</select></label>
            <label>Capital price per unit<input required type="number" min="0" max="9999999999.99" step="0.01" value={String(form.unit_cost ?? "")} onChange={(e) => setForm({ ...form, unit_cost: e.target.value })} /></label>
            <p className="form-hint">Saved by supplier and product; matching prices prefill new purchase orders.</p>
          </>}
          {tab === "purchases" && <>
            {receivingPurchaseId === null ? <>
              <label>Supplier<select required value={String(form.supplier_id ?? "")} onChange={(e) => {
                const supplierId = e.target.value;
                setForm({ ...form, supplier_id: supplierId });
                setPurchaseItems((current) => current.map((item) => {
                  const capitalPrice = supplierPrices.find((price) =>
                    price.supplier_id === Number(supplierId) && price.product_id === Number(item.product_id));
                  return { ...item, unit_cost: capitalPrice ? String(capitalPrice.unit_cost) : "" };
                }));
              }}><option value="">Select supplier</option>{suppliers.map((supplier) => <option key={supplier.id} value={supplier.id}>{supplier.name}</option>)}</select></label>
              {purchaseItems.map((item, index) => <div className="purchase-item-row" key={index}>
                <h3>Product {index + 1}</h3>
                <label>Product<select required value={item.product_id} onChange={(e) => updatePurchaseItem(index, "product_id", e.target.value)}><option value="">Select product</option>{products.map((product) => <option key={product.id} value={product.id}>{product.name}</option>)}</select></label>
                <label>Ordered quantity<input required type="number" min="1" step="1" value={item.ordered_quantity} onChange={(e) => updatePurchaseItem(index, "ordered_quantity", e.target.value)} /></label>
                <label>Estimated unit cost<input required type="number" min="0" step="0.01" value={item.unit_cost} onChange={(e) => updatePurchaseItem(index, "unit_cost", e.target.value)} /></label>
                {purchaseItems.length > 1 && <button type="button" className="remove-transfer-item" onClick={() => setPurchaseItems((current) => current.filter((_, itemIndex) => itemIndex !== index))}>Remove product</button>}
              </div>)}
              <button type="button" className="add-transfer-item" onClick={() => setPurchaseItems((current) => [...current, {
                product_id: "", ordered_quantity: "", unit_cost: "",
              }])}>Add another product</button>
            </> : <>
              <label>Supplier receipt reference<input required maxLength={200} value={String(form.receipt_reference ?? "")} onChange={(e) => setForm({ ...form, receipt_reference: e.target.value })} /></label>
              <label>Supplier receipt date<input required type="date" value={String(form.receipt_date ?? "")} onChange={(e) => setForm({ ...form, receipt_date: e.target.value })} /></label>
              {receivingItems.map((item, index) => <div className="purchase-item-row" key={item.id}>
                <h3>{item.product} · ordered {item.ordered_quantity}</h3>
                <label>Supplier receipt quantity<input required type="number" min="0" step="1" value={item.receipt_quantity} onChange={(e) => updateReceivingItem(index, "receipt_quantity", e.target.value)} /></label>
                <label>Counted quantity<input required type="number" min="0" step="1" value={item.counted_quantity} onChange={(e) => updateReceivingItem(index, "counted_quantity", e.target.value)} /></label>
                <label>Damaged quantity<input required type="number" min="0" step="1" value={item.damaged_quantity} onChange={(e) => updateReceivingItem(index, "damaged_quantity", e.target.value)} /></label>
                <label>Receipt unit cost<input required type="number" min="0" step="0.01" value={item.unit_cost} onChange={(e) => updateReceivingItem(index, "unit_cost", e.target.value)} /></label>
              </div>)}
              {purchaseCountsDiffer && <label className="checkbox-label"><input required type="checkbox" checked={form.discrepancy_confirmed === true} onChange={(e) => setForm({ ...form, discrepancy_confirmed: e.target.checked })} /> I have flagged all differences between the receipt and physical counts.</label>}
              <button type="button" className="secondary" onClick={() => { setReceivingPurchaseId(null); setReceivingItems([]); setForm({}); }}>Cancel stock-in</button>
            </>}
          </>}
          {tab === "returns" && <>
            <label>Receipt / sale ID<input required type="number" min="1" step="1" value={String(form.receipt_reference || "")} onChange={(e) => setForm({ ...form, receipt_reference: e.target.value })} /></label>
            <label>Product on receipt<select required value={String(form.product_id || "")} onChange={(e) => setForm({ ...form, product_id: e.target.value })}><option value="">Select product</option>{products.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}</select></label>
            <label>Bottle quantity<input required type="number" min="1" step="1" value={String(form.quantity || "")} onChange={(e) => setForm({ ...form, quantity: e.target.value })} /></label>
          </>}
          {tab === "damaged" && <>{input("location","Location","text",[["warehouse","warehouse"],["store","store"]].map(([value,label]) => ({ value,label })))}{input("product_id","Product","text",products.map((p) => ({ value: p.id, label: p.name })))}{input("quantity","Quantity","number")}{input("reason","Reason")}{input("unit_cost","Unit cost","number")}</>}
          {tab === "deliveries" && <>
            <label>Sale ID<input required type="number" min="1" step="1" value={String(form.sale_id ?? "")} onChange={(e) => setForm({ ...form, sale_id: e.target.value })} /></label>
            <label>Customer<input required value={String(form.customer_name ?? "")} onChange={(e) => setForm({ ...form, customer_name: e.target.value })} /></label>
            <label>Destination<input required value={String(form.destination ?? "")} onChange={(e) => setForm({ ...form, destination: e.target.value })} /></label>
            <label>Driver<input required value={String(form.driver_name ?? "")} onChange={(e) => setForm({ ...form, driver_name: e.target.value })} /></label>
          </>}
          {tab === "shifts" && <>
            {input("location","Location","text",[["store","store"],["warehouse","warehouse"]].map(([value,label]) => ({ value,label })))}
            {CASH_DENOMINATIONS.map(({ key, label }) => <label key={key}>{label} count<input required type="number" min="0" step="1" value={String(form[`cash_${key}`] ?? "0")} onChange={(e) => setForm({ ...form, [`cash_${key}`]: e.target.value })} /></label>)}
            {input("inventory_mismatch","Inventory mismatch","number")}
          </>}
          {tab === "expenses" && <>{input("location","Location","text",[["store","store"],["warehouse","warehouse"]].map(([value,label]) => ({ value,label })))}{input("purpose","Purpose")}{input("amount","Amount","number")}</>}
          <button type="submit">{tab === "customers" && editingCustomerId !== null ? "Save Suki decision" : tab === "purchases" ? receivingPurchaseId === null ? "Create purchase order" : "Complete stock-in" : "Save record"}</button>
        </form>{message && <p className="form-message">{message}</p>}</article>}
        <article className="panel"><h2>{tab === "stock-ledger" ? "Recent stock movements" : "Records"}</h2><DataTable headers={headers[tab]} rows={rows} /></article>
      </div>
    </section>
  );
}

function Reports() {
  const today = new Date();
  const toDateInput = (date: Date) => `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
  const initialFilters = {
    start_date: toDateInput(new Date(today.getFullYear(), today.getMonth(), 1)),
    end_date: toDateInput(today),
    location: "all",
  };
  const [filters, setFilters] = useState(initialFilters);
  const [appliedFilters, setAppliedFilters] = useState(initialFilters);
  const [report, setReport] = useState<Report | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  useEffect(() => {
    let active = true;
    setLoading(true);
    setReport(null);
    setError("");
    api<Report>(`/api/reports?${new URLSearchParams(appliedFilters)}`)
      .then((result) => { if (active) setReport(result); })
      .catch((err: unknown) => { if (active) { setReport(null); setError(errorMessage(err)); } })
      .finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [appliedFilters]);
  const exportCSV = () => {
    if (!report) return;
    const rows = [
      ["Report", "Mixwise Marketing"],
      ["Start date", appliedFilters.start_date || "All"],
      ["End date", appliedFilters.end_date || "All"],
      ["Location", appliedFilters.location],
      ["Sales total", Number(report.sales_total).toFixed(2)],
      ["Product revenue (excludes bottle deposits)", Number(report.product_revenue).toFixed(2)],
      ["Bottle deposits held", Number(report.bottle_deposits).toFixed(2)],
      ["Bottle refunds paid", Number(report.bottle_refunds).toFixed(2)],
      ["Purchase cost", Number(report.purchase_cost).toFixed(2)],
      ["Petty expenses", Number(report.expenses_total).toFixed(2)],
      ["Payroll cost (not location-allocated)", Number(report.payroll_cost).toFixed(2)],
      ["Estimated operating profit", report.estimated_profit == null ? "Unavailable for location-filtered reports" : Number(report.estimated_profit).toFixed(2)],
      [],
      ["Fast-moving items", "Product", "Units sold"],
      ...(report.fast_moving_items || []).map((item) => ["", item.product, item.units_sold]),
      [],
      ["Slow-moving items", "Product", "Units sold"],
      ...(report.slow_moving_items || []).map((item) => ["", item.product, item.units_sold]),
    ];
    const csv = rows.map((row) => row.map((value) => `"${String(value ?? "").replace(/"/g, '""')}"`).join(",")).join("\r\n");
    const blob = new Blob(["\uFEFF", csv], { type: "text/csv;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `mixwise-report-${appliedFilters.start_date || "all"}-${appliedFilters.end_date || "all"}-${appliedFilters.location}.csv`;
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 0);
  };
  return (
    <section className="reports-page"><div className="page-heading"><div><p className="eyebrow">Reports</p><h1>Owner reports</h1></div>
      <div className="report-actions no-print"><button type="button" disabled={!report} onClick={exportCSV}>Export CSV</button><button type="button" onClick={() => window.print()}>Print</button></div>
    </div>
      <form className="report-filters no-print" onSubmit={(event) => { event.preventDefault(); setAppliedFilters({ ...filters }); }}>
        <label>Start date<input required type="date" value={filters.start_date} onChange={(event) => setFilters({ ...filters, start_date: event.target.value })} /></label>
        <label>End date<input required type="date" value={filters.end_date} onChange={(event) => setFilters({ ...filters, end_date: event.target.value })} /></label>
        <label>Location<select value={filters.location} onChange={(event) => setFilters({ ...filters, location: event.target.value })}><option value="all">All locations</option><option value="store">Store</option><option value="warehouse">Warehouse</option></select></label>
        <button type="submit">{loading ? "Updating..." : "Apply filters"}</button>
      </form>
      <p className="report-scope">Showing {appliedFilters.start_date} through {appliedFilters.end_date} · {appliedFilters.location === "all" ? "all locations" : appliedFilters.location}</p>
      {error && <p className="error" role="alert">{error}</p>}
      <div className="stats-grid">
        <StatCard label="Sales total (incl. deposits)" value={report ? `₱${Number(report.sales_total).toLocaleString()}` : "—"} tone="green" />
        <StatCard label="Product revenue" value={report ? `₱${Number(report.product_revenue).toLocaleString()}` : "—"} tone="green" />
        <StatCard label="Bottle deposits held" value={report ? `₱${Number(report.bottle_deposits).toLocaleString()}` : "—"} tone="amber" />
        <StatCard label="Bottle refunds paid" value={report ? `₱${Number(report.bottle_refunds).toLocaleString()}` : "—"} tone="amber" />
        <StatCard label="Purchase spending" value={report ? `₱${Number(report.purchase_cost).toLocaleString()}` : "—"} tone="amber" />
        <StatCard label="Petty expenses" value={report ? `₱${Number(report.expenses_total).toLocaleString()}` : "—"} tone="amber" />
        <StatCard label="Accrued payroll (all locations)" value={report ? `₱${Number(report.payroll_cost).toLocaleString()}` : "—"} tone="blue" />
        <StatCard label="Estimated operating profit" value={!report ? "—" : report.estimated_profit == null ? "N/A" : `₱${Number(report.estimated_profit).toLocaleString()}`} tone="violet" />
      </div>
      <p className="report-note">Estimated operating profit uses product revenue minus purchase spending, accrued payroll, and petty expenses; bottle deposits and refunds are reported separately. Purchase spending is not sale-level cost of goods sold, so this is not an accounting profit figure. Payroll is not attributed to a location, so profit is shown only when all locations are selected.</p>
      <div className="two-column">
        <article className="panel"><h2>Fast-moving items</h2><DataTable headers={["Product","Units sold"]} rows={(report?.fast_moving_items || []).map((item) => [item.product,item.units_sold])} /></article>
        <article className="panel"><h2>Slow-moving items (including no sales)</h2><DataTable headers={["Product","Units sold"]} rows={(report?.slow_moving_items || []).map((item) => [item.product,item.units_sold])} /></article>
      </div>
    </section>
  );
}

function UserManagement() {
  const [users, setUsers] = useState<User[]>([]);
  const [form, setForm] = useState({ name: "", username: "", password: "", role: "store_cashier" });
  const [message, setMessage] = useState("");
  const load = () => api<User[]>("/api/users").then(setUsers).catch(() => setUsers([]));
  useEffect(() => { void load(); }, []);
  const create = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    try { await api<unknown>("/api/users", { method: "POST", body: JSON.stringify(form) }); setMessage("Account created."); setForm({ name: "", username: "", password: "", role: "store_cashier" }); load(); } catch (err) { setMessage(errorMessage(err)); }
  };
  const updateStatus = async (id: number, active: boolean) => {
    await api<unknown>("/api/users", { method: "PUT", body: JSON.stringify({ id, active }) });
    load();
  };
  return (
    <section><div className="page-heading"><div><p className="eyebrow">Administration</p><h1>User accounts</h1></div></div>
      <div className="two-column"><article className="panel"><h2>Create account</h2><form className="grid-form" onSubmit={create}>
        <label>Name<input required value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></label>
        <label>Username<input required value={form.username} onChange={(e) => setForm({ ...form, username: e.target.value })} /></label>
        <label>Password<input required type="password" value={form.password} onChange={(e) => setForm({ ...form, password: e.target.value })} /></label>
        <label>Role<select value={form.role} onChange={(e) => setForm({ ...form, role: e.target.value })}><option value="owner">Owner</option><option value="warehouse_cashier">Warehouse cashier</option><option value="store_cashier">Store cashier</option></select></label>
        <button type="submit">Create account</button>
      </form>{message && <p className="form-message">{message}</p>}</article>
      <article className="panel"><h2>Accounts</h2><DataTable headers={["Name","Username","Role","Status"]} rows={users.map((u) => [u.name,u.username,u.role,u.active ? <button onClick={() => updateStatus(u.id,false)}>Deactivate</button> : <button onClick={() => updateStatus(u.id,true)}>Activate</button>])} /></article></div>
    </section>
  );
}

function DataTable({ headers, rows }: { headers: string[]; rows: ReactNode[][] }) {
  if (!rows.length) return <p className="empty">No records yet.</p>;
  return <div className="table-wrap"><table><thead><tr>{headers.map((h) => <th key={h}>{h}</th>)}</tr></thead><tbody>{rows.map((row, i) => <tr key={i}>{row.map((cell, j) => <td key={j}>{cell}</td>)}</tr>)}</tbody></table></div>;
}

const navItems = [
  ["dashboard","Overview"],["sales","Sales"],["inventory","Inventory"],["products","Products"],
  ["operations","Operations"],["payroll","Payroll"],["reports","Reports"],["users","User accounts"]
];

function App() {
  const [user, setUser] = useState<User | null>(null);
  const [page, setPage] = useState("dashboard");
  useEffect(() => {
    if (localStorage.getItem("mixwise_token")) api<User>("/api/me").then(setUser).catch(() => localStorage.removeItem("mixwise_token"));
  }, []);
  if (!user) return <Login onLogin={setUser} />;
  const logout = () => { localStorage.removeItem("mixwise_token"); setUser(null); };
  const visibleNav = navItems.filter(([id]) => {
    if (user.role === "owner") return true;
    if (user.role === "warehouse_cashier") return ["dashboard","sales","inventory","products","operations","payroll"].includes(id);
    if (user.role === "store_cashier") return ["dashboard","sales","inventory","operations","payroll"].includes(id);
    return id === "dashboard";
  });
  return (
    <div className="app-shell">
      <aside>
        <div className="sidebar-brand"><div className="brand-mark small">M</div><div><strong>Mixwise</strong><span>Marketing</span></div></div>
        <nav>{visibleNav.map(([id,label]) => <button key={id} className={page === id ? "active" : ""} onClick={() => setPage(id)}>{label}</button>)}</nav>
        <button className="logout" onClick={logout}>Sign out</button>
      </aside>
      <main className="content">
        <header className="topbar"><span>{user.role.replace("_"," ").replace("_"," ")}</span><div className="avatar">{user.name.charAt(0)}</div></header>
        {page === "dashboard" && <Dashboard />}
        {page === "sales" && <Sales user={user} />}
        {page === "inventory" && <Inventory user={user} />}
        {page === "products" && <Products user={user} />}
        {page === "operations" && <Operations user={user} />}
        {page === "payroll" && <Payroll user={user} />}
        {page === "reports" && <Reports />}
        {page === "users" && <UserManagement />}
      </main>
    </div>
  );
}

export default App;
