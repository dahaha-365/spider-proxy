//! Blocking (synchronous) SpiderProxy facade behind the `blocking` feature.
//!
//! Operations are executed on a dedicated worker thread owning a
//! current-thread Tokio runtime, so the blocking API can be used from plain
//! synchronous code and does not panic when invoked inside another runtime.

use std::future::Future;
use std::path::Path;
use std::sync::Arc;
use std::sync::mpsc::{self, Sender, SyncSender};
use std::thread;

use reqwest::Method;

use crate::client::{
    ProxyRequestOptions, ProxyResponse, ProxyStats, SpiderProxy, SpiderProxyBuilder,
};
use crate::error::ProxyError;
use crate::health::NodeHealth;
use crate::models::ProxyNode;

type Job = Box<dyn FnOnce(&tokio::runtime::Runtime) + Send>;

fn run_on<T, F>(tx: &Sender<Job>, future: F) -> T
where
    T: Send + 'static,
    F: Future<Output = T> + Send + 'static,
{
    let (reply_tx, reply_rx): (SyncSender<T>, _) = mpsc::sync_channel(1);
    let job: Job = Box::new(move |runtime| {
        let value = runtime.block_on(future);
        let _ = reply_tx.send(value);
    });
    if tx.send(job).is_err() {
        panic!("blocking worker thread is not running");
    }
    reply_rx
        .recv()
        .expect("blocking worker thread dropped result")
}

/// Synchronous wrapper around `SpiderProxy`.
pub struct BlockingSpiderProxy {
    proxy: Arc<SpiderProxy>,
    tx: Sender<Job>,
}

impl BlockingSpiderProxy {
    /// Build a blocking client from the same builder as the async client.
    pub fn new(builder: SpiderProxyBuilder) -> Result<Self, ProxyError> {
        let (tx, rx) = mpsc::channel::<Job>();
        thread::Builder::new()
            .name("spider-proxy-blocking".to_string())
            .spawn(move || {
                let runtime = match tokio::runtime::Builder::new_current_thread()
                    .enable_all()
                    .build()
                {
                    Ok(runtime) => runtime,
                    Err(_) => return,
                };
                while let Ok(job) = rx.recv() {
                    job(&runtime);
                }
            })
            .map_err(|err| {
                ProxyError::config(format!("failed to spawn blocking worker thread: {err}"))
            })?;
        let proxy = run_on(&tx, async move { builder.build() })?;
        Ok(BlockingSpiderProxy {
            proxy: Arc::new(proxy),
            tx,
        })
    }

    /// Convenience constructor from a main config file.
    pub fn from_file(path: impl AsRef<Path>) -> Result<Self, ProxyError> {
        BlockingSpiderProxy::new(SpiderProxy::builder().config_file(path.as_ref().to_path_buf()))
    }

    /// Synchronous GET.
    pub fn get(&self, url: &str) -> Result<ProxyResponse, ProxyError> {
        let proxy = self.proxy.clone();
        let url = url.to_string();
        run_on(&self.tx, async move { proxy.get(&url).await })
    }

    /// Synchronous POST with an optional raw body.
    pub fn post(&self, url: &str, body: Option<Vec<u8>>) -> Result<ProxyResponse, ProxyError> {
        let proxy = self.proxy.clone();
        let url = url.to_string();
        run_on(&self.tx, async move { proxy.post(&url, body).await })
    }

    /// Synchronous arbitrary-method request.
    pub fn request(
        &self,
        method: Method,
        url: &str,
        options: ProxyRequestOptions,
    ) -> Result<ProxyResponse, ProxyError> {
        let proxy = self.proxy.clone();
        let url = url.to_string();
        run_on(&self.tx, async move {
            proxy.request(method, &url, options).await
        })
    }

    /// Configured nodes.
    pub fn nodes(&self) -> Vec<ProxyNode> {
        self.proxy.nodes()
    }

    /// Current per-node health metrics.
    pub fn health(&self) -> Vec<NodeHealth> {
        self.proxy.health()
    }

    /// Aggregate client statistics.
    pub fn stats(&self) -> ProxyStats {
        self.proxy.stats()
    }

    /// Explicitly close the client.
    pub fn close(&self) {
        let proxy = self.proxy.clone();
        run_on(&self.tx, async move { proxy.close().await });
    }
}
