//! Snowflake read directly, under the queries of the DSS connections the
//! settings name.

use std::sync::{Arc, OnceLock};

use anyhow::{Result, anyhow};
use futures::FutureExt;
use futures::future::BoxFuture;

use super::Server;
use crate::config::Snowflake;
use crate::dss::data::QueryTarget;
use crate::dss::{Column, DirectRoute, DirectRunner, Rows};
use crate::snowflake;

/// Answers a DSS connection's queries from Snowflake directly.
struct SnowRunner {
    /// Why there is no client: said on every query, never skipped.
    client: std::result::Result<snowflake::Client, String>,
}

impl DirectRunner for SnowRunner {
    fn rows<'a>(&'a self, sql: &'a str, limit: i64) -> BoxFuture<'a, Result<Rows>> {
        async move {
            let c = self.client.as_ref().map_err(|e| anyhow!("{e}"))?;
            let res = c.query(sql, limit, None).await?;
            Ok(Rows {
                header: res.header,
                rows: res.rows,
                more: res.more,
                schema: res.columns.into_iter().map(|c| Column::new(c.name, c.r#type)).collect(),
            })
        }
        .boxed()
    }

    fn describe(&self) -> String {
        match &self.client {
            Ok(c) => format!("Snowflake direct ({})", c.account()),
            Err(_) => "Snowflake direct".into(),
        }
    }
}

impl Server {
    /// The routing every DSS client gets: the queries of the Snowflake
    /// connections named in the settings go to Snowflake, the rest to DSS. A
    /// direct connection that cannot be built — no token — answers with that
    /// reason rather than quietly handing the query back to DSS: the person
    /// asked for these reads to bypass DSS, and a silent fallback would read
    /// through other rights than the ones they set up.
    pub(crate) fn snowflake_route(&self, cfg: &Snowflake) -> Option<DirectRoute> {
        if !cfg.enabled() {
            return None;
        }
        let cfg = cfg.clone();
        let token = cfg.resolve_token(self.secrets()).map(|(t, _)| t);
        let runner: OnceLock<Arc<dyn DirectRunner>> = OnceLock::new();
        Some(Arc::new(move |t: &QueryTarget| {
            let named = cfg.connections.iter().any(|c| c.trim().eq_ignore_ascii_case(&t.connection));
            if !t.r#type.eq_ignore_ascii_case("Snowflake") || !named {
                return None;
            }
            Some(runner.get_or_init(|| Arc::new(new_runner(&cfg, &token))).clone())
        }))
    }
}

fn new_runner(cfg: &Snowflake, token: &Result<String>) -> SnowRunner {
    let client = match token {
        Err(e) => Err(format!("{e:#}")),
        Ok(token) => snowflake::Client::new(
            snowflake::Config {
                account: cfg.account.clone(),
                warehouse: cfg.warehouse.clone(),
                role: cfg.role.clone(),
                database: cfg.database.clone(),
                schema: cfg.schema.clone(),
                ..Default::default()
            },
            token,
        )
        .map_err(|e| format!("{e:#}")),
    };
    SnowRunner { client }
}
