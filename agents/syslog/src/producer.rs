use std::time::Duration;

use anyhow::{Context, Result};
use rdkafka::config::ClientConfig;
use rdkafka::producer::{FutureProducer, FutureRecord, Producer};
use rdkafka::util::Timeout;

use crate::event::SyslogEvent;

pub struct KafkaProducer {
    inner: FutureProducer,
    topic: String,
}

impl KafkaProducer {
    pub fn new(brokers: &str, topic: &str) -> Result<Self> {
        let inner = ClientConfig::new()
            .set("bootstrap.servers", brokers)
            .set("acks", "all")
            .set("enable.idempotence", "true")
            .set("retries", "2147483647")
            .set("max.in.flight.requests.per.connection", "5")
            .set("delivery.timeout.ms", "30000")
            .set("request.timeout.ms", "10000")
            .set("retry.backoff.ms", "100")
            .set("retry.backoff.max.ms", "1000")
            .set("linger.ms", "5")
            .set("compression.type", "lz4")
            .set("queue.buffering.max.messages", "10000")
            .set("queue.buffering.max.kbytes", "65536")
            .create::<FutureProducer>()
            .context("create Kafka producer")?;

        Ok(Self {
            inner,
            topic: topic.to_string(),
        })
    }

    pub async fn send(&self, event: &SyslogEvent) -> Result<()> {
        let payload = serde_json::to_string(event)?;
        let record = FutureRecord::to(&self.topic)
            .key(&event.hostname)
            .payload(&payload);

        self.inner
            .send(record, Timeout::After(Duration::from_secs(0)))
            .await
            .map_err(|(err, _)| anyhow::anyhow!("Kafka delivery failed: {err}"))?;
        Ok(())
    }

    pub fn flush(&self, timeout: Duration) {
        let _ = self.inner.flush(timeout);
    }
}
